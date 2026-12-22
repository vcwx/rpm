package actions

import (
	"context"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/vcwx/rpm/cache/hashing"
	"github.com/vcwx/rpm/config"
	"github.com/vcwx/rpm/dag"
	rpmexec "github.com/vcwx/rpm/exec"
	"github.com/vcwx/rpm/glob"
	"github.com/vcwx/rpm/logger"
	"github.com/vcwx/rpm/models"
	"github.com/vcwx/rpm/reload"
	"github.com/vcwx/rpm/watcher"
)

type DevAction struct {
	config *config.Config
	graph  *dag.Graph
	log    logger.Logger
}

type buildRunner func(ctx context.Context, targetIDs []string) error

type buildStatus int

const (
	buildStatusNoop buildStatus = iota
	buildStatusRan
	buildStatusShared
)

type fileVersion struct {
	size     int64
	modified int64
	hash     string
}

type buildInputs struct {
	repoRoot string
	patterns []string
	outputs  []string
	ignored  [][]string
}

type bundleBuild struct {
	mu         sync.Mutex
	inputs     buildInputs
	changedAt  time.Time
	finishedAt time.Time
	files      map[string]fileVersion
	err        error
}

type bundleBuildCoordinator struct {
	targetsByBundle map[string][]string
	run             buildRunner
	builds          map[string]*bundleBuild
	window          time.Duration
	mu              sync.Mutex
}

func NewDevAction(cfg *config.Config, graph *dag.Graph, log logger.Logger) *DevAction {
	return &DevAction{
		config: cfg,
		graph:  graph,
		log:    log,
	}
}

func (a *DevAction) Execute(ctx context.Context, targetIDs []string) (*models.Result, error) {
	start := time.Now()
	result := &models.Result{}
	devCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	targetNodes := make([]*dag.Node, 0, len(targetIDs))
	for _, id := range targetIDs {
		node, ok := a.graph.Nodes[id]
		if !ok {
			return nil, &dag.TargetNotFoundError{ID: id}
		}
		targetNodes = append(targetNodes, node)
	}

	if err := a.runBuilds(devCtx, targetIDs); err != nil {
		return nil, err
	}

	coordinator := newBundleBuildCoordinator(buildTargetsByBundle(a.graph, targetIDs), a.runBuilds)
	coordinator.builds = a.bundleBuilds(targetNodes, coordinator.targetsByBundle)

	var wg sync.WaitGroup
	failures := make(chan models.FailedTarget, len(targetNodes))

	for _, node := range targetNodes {
		wg.Go(func() {
			err := a.runDevTarget(devCtx, node, coordinator)
			if err == nil || devCtx.Err() != nil {
				return
			}
			a.log.WithPrefix(node.ID).Error("failed", logger.Err(err))
			failures <- models.FailedTarget{ID: node.ID, Error: err}
			cancel()
		})
	}
	wg.Wait()
	close(failures)
	for failure := range failures {
		result.Failed = append(result.Failed, failure)
	}

	result.Duration = time.Since(start)
	return result, nil
}

func (a *DevAction) runDevTarget(ctx context.Context, node *dag.Node, coordinator *bundleBuildCoordinator) error {
	target := node.Target
	targetLog := a.log.WithPrefix(target.ID())
	options := func() *rpmexec.ShellOptions {
		return shellOptions(a.config, target, targetLog.Output(os.Stdout), targetLog.Output(os.Stderr))
	}

	if !target.Config.Reload {
		targetLog.Info("starting (reload disabled)...")
		return rpmexec.RunCommand(ctx, target.Cmd, options())
	}

	var process *rpmexec.Process
	var stopRunning context.CancelFunc

	stop := func(stopCtx context.Context) {
		if process != nil {
			stopRunning()
			process.Stop(stopCtx)
		}
	}

	start := func() error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		targetLog.Info("starting...")
		started, err := rpmexec.StartProcess(ctx, target.Cmd, options())
		if err != nil {
			targetLog.Error("failed to start", logger.Err(err))
			return err
		}
		process = started
		var running context.Context
		running, stopRunning = context.WithCancel(ctx)
		go reportExit(running, started, targetLog)
		return nil
	}

	server := func(change reload.Change) reload.Server {
		event := "file changed, restarting..."
		return reload.Server{
			Ref: change.Ref,
			Build: func() (time.Time, error) {
				coordinator.recordChange(target.BundleName, change.Received)
				status, err := coordinator.Build(ctx, target.BundleName)
				if ctx.Err() != nil {
					return time.Time{}, ctx.Err()
				}
				if err != nil {
					targetLog.Error("build failed, not restarting", logger.Err(err))
				}
				if status == buildStatusRan {
					event = "file changed, rebuilding..."
				}
				return coordinator.builtAt(target.BundleName), err
			},
			Stop: func(stopCtx context.Context) {
				targetLog.Info(event, logger.String("path", change.Path))
				targetLog.Info("restarting...")
				stop(stopCtx)
			},
			Start: start,
		}
	}

	_ = start()

	servers := reload.NewServers(*a.config.Repo().Stop.Reload)
	go func() {
		watched := []reload.Target{a.watched(target, coordinator.inputs(target.BundleName))}
		err := reload.Watch(ctx, watched, watcher.DefaultDebounce, func(change reload.Change) {
			_ = servers.Reload(ctx, server(change), change.Received)
		})
		if err != nil {
			targetLog.Error("stopped watching for changes", logger.Err(err))
		}
	}()

	<-ctx.Done()
	servers.Close()
	stop(context.WithoutCancel(ctx))
	return nil
}

func (a *DevAction) watched(target *models.Target, builds buildInputs) reload.Target {
	patterns := slices.Concat(a.config.WatchPatterns(target), builds.patterns)
	return reload.Target{
		Ref:      target.ID(),
		Patterns: patterns,
		Ignore:   slices.Concat(a.config.WatchIgnore(target, patterns), builds.outputs),
	}
}

func reportExit(running context.Context, process *rpmexec.Process, log logger.Logger) {
	err := process.WaitExit()
	if running.Err() != nil {
		return
	}
	if err != nil {
		log.Error("exited, waiting for changes...", logger.Err(err))
		return
	}
	log.Info("exited, waiting for changes...")
}

func (a *DevAction) DryRun(targetIDs []string) {
	for _, id := range targetIDs {
		node, ok := a.graph.Nodes[id]
		if !ok {
			a.log.Error("target not found", logger.String("id", id))
			continue
		}

		logTargetPlan(a.log, a.config, node.Target)
	}
}

func (a *DevAction) runBuilds(ctx context.Context, targetIDs []string) error {
	sorted, err := a.graph.SubgraphFor(targetIDs).TopologicalSort()
	if err != nil {
		return err
	}

	for _, node := range sorted {
		target := node.Target
		if strings.HasSuffix(target.Name, "_dev") || strings.HasSuffix(target.Name, "_serve") {
			continue
		}

		targetLog := a.log.WithPrefix(target.ID())
		if strings.HasSuffix(target.Name, "_build") {
			targetLog.Info("building...")
		} else {
			targetLog.Info("running dependency...")
		}

		if err = runTargetCommand(ctx, a.config, target, targetLog.Writer()); err != nil {
			if ctx.Err() == nil {
				targetLog.Error("build failed", logger.Err(err))
			}
			return err
		}
	}

	return nil
}

func buildTargetsByBundle(graph *dag.Graph, targetIDs []string) map[string][]string {
	selected := make(map[string]bool, len(targetIDs))
	for _, id := range targetIDs {
		selected[graph.Nodes[id].Target.BundleName] = true
	}

	targetsByBundle := make(map[string][]string)
	for _, node := range graph.SortedNodes() {
		bundle := node.Target.BundleName
		if selected[bundle] && strings.HasSuffix(node.Target.Name, "_build") {
			targetsByBundle[bundle] = append(targetsByBundle[bundle], node.ID)
		}
	}
	return targetsByBundle
}

func (a *DevAction) bundleBuilds(devNodes []*dag.Node, buildTargets map[string][]string) map[string]*bundleBuild {
	repoRoot := a.config.RepoRoot()
	builds := make(map[string]*bundleBuild, len(buildTargets))
	for bundle, targetIDs := range buildTargets {
		inputs := buildInputs{repoRoot: repoRoot}
		for _, node := range a.graph.SubgraphFor(targetIDs).Nodes {
			targetRoot := filepath.Join(repoRoot, node.Target.BundlePath)
			inputs.patterns = append(inputs.patterns, a.config.WatchPatterns(node.Target)...)
			inputs.outputs = append(inputs.outputs, glob.ResolveOutputs(repoRoot, targetRoot, node.Target.Out)...)
		}
		for _, node := range devNodes {
			if node.Target.BundleName == bundle && node.Target.Config.Reload {
				inputs.ignored = append(inputs.ignored, a.config.WatchIgnore(node.Target, inputs.patterns))
			}
		}
		builds[bundle] = &bundleBuild{inputs: inputs}
	}
	return builds
}

func (i buildInputs) scan(previous map[string]fileVersion) map[string]fileVersion {
	versions := make(map[string]fileVersion)
	for _, pattern := range i.patterns {
		files, err := glob.ExpandInput(pattern, nil)
		if err != nil {
			continue
		}
		for _, file := range files {
			if _, scanned := versions[file]; scanned || i.excludes(file) {
				continue
			}
			if info, err := os.Stat(file); err == nil && info.Mode().IsRegular() {
				version := fileVersion{size: info.Size(), modified: info.ModTime().UnixNano(), hash: previous[file].hash}
				if version != previous[file] {
					version.hash, _ = hashing.HashFile(file)
				}
				versions[file] = version
			}
		}
	}
	return versions
}

func (i buildInputs) excludes(file string) bool {
	folders := strings.Split(strings.TrimPrefix(filepath.Dir(file), i.repoRoot), string(filepath.Separator))
	return slices.ContainsFunc(folders, glob.SkipsDir) ||
		slices.ContainsFunc(i.outputs, func(output string) bool { return glob.MatchTree(output, file) }) ||
		!slices.ContainsFunc(i.ignored, func(ignored []string) bool { return !glob.MatchIgnored(ignored, file) })
}

func sameContent(before, after fileVersion) bool {
	return before.hash == after.hash
}

func newBundleBuildCoordinator(targetsByBundle map[string][]string, run buildRunner) *bundleBuildCoordinator {
	return &bundleBuildCoordinator{
		targetsByBundle: targetsByBundle,
		run:             run,
		builds:          make(map[string]*bundleBuild),
		window:          200 * time.Millisecond,
	}
}

func (c *bundleBuildCoordinator) Build(ctx context.Context, bundleName string) (buildStatus, error) {
	build := c.bundleBuild(bundleName)
	build.mu.Lock()
	defer build.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return buildStatusShared, err
	}

	files := build.inputs.scan(build.files)
	noticedDuringBuild := !build.finishedAt.IsZero() && build.changedAt.Sub(build.finishedAt) <= c.window
	if noticedDuringBuild && maps.EqualFunc(build.files, files, sameContent) {
		return buildStatusShared, build.err
	}

	status := buildStatusNoop
	build.files, build.err = files, nil
	if targetIDs := c.targetsByBundle[bundleName]; len(targetIDs) > 0 {
		build.err = c.run(ctx, targetIDs)
		status = buildStatusRan
	}
	build.finishedAt = time.Now()
	return status, build.err
}

func (c *bundleBuildCoordinator) recordChange(bundleName string, received time.Time) {
	build := c.bundleBuild(bundleName)
	build.mu.Lock()
	defer build.mu.Unlock()
	if received.After(build.changedAt) {
		build.changedAt = received
	}
}

func (c *bundleBuildCoordinator) inputs(bundleName string) buildInputs {
	return c.bundleBuild(bundleName).inputs
}

func (c *bundleBuildCoordinator) builtAt(bundleName string) time.Time {
	if len(c.targetsByBundle[bundleName]) == 0 {
		return time.Time{}
	}
	build := c.bundleBuild(bundleName)
	build.mu.Lock()
	defer build.mu.Unlock()
	return build.finishedAt
}

func (c *bundleBuildCoordinator) bundleBuild(bundleName string) *bundleBuild {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.builds[bundleName] == nil {
		c.builds[bundleName] = &bundleBuild{}
	}
	return c.builds[bundleName]
}
