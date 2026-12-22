package actions

import (
	"context"
	"sync"
	"time"

	"github.com/vcwx/rpm/config"
	"github.com/vcwx/rpm/dag"
	"github.com/vcwx/rpm/exec"
	"github.com/vcwx/rpm/logger"
	"github.com/vcwx/rpm/models"
	"github.com/vcwx/rpm/stores/builds"
	"github.com/vcwx/rpm/version"
)

type BuildAction struct {
	config    *config.Config
	graph     *dag.Graph
	store     *builds.Store
	validator *builds.Validator
	log       logger.Logger
	parallel  int
	force     bool
	rebuilt   map[string]bool
	hashes    map[string]string
	mu        sync.RWMutex
}

func NewBuildAction(cfg *config.Config, graph *dag.Graph, store *builds.Store, log logger.Logger, parallel int, force bool) *BuildAction {
	return &BuildAction{
		config:    cfg,
		graph:     graph,
		store:     store,
		validator: builds.NewValidator(cfg.RepoRoot(), cfg.Repo().Shell, version.Version, store),
		log:       log,
		parallel:  parallel,
		force:     force,
		rebuilt:   make(map[string]bool),
		hashes:    make(map[string]string),
	}
}

func (a *BuildAction) Execute(ctx context.Context, targetIDs []string) (*models.Result, error) {
	start := time.Now()
	result := &models.Result{}

	sorted, err := a.graph.SubgraphFor(targetIDs).TopologicalSort()
	if err != nil {
		return nil, err
	}

	executor := exec.NewParallelExecutor(a.parallel)
	results := executor.Execute(ctx, sorted, func(ctx context.Context, node *dag.Node) error {
		return a.buildTarget(ctx, node)
	})

	for id, err := range results {
		switch {
		case err != nil:
			result.Failed = append(result.Failed, models.FailedTarget{
				ID:    id,
				Error: err,
			})
		case a.wasRebuilt(id):
			result.Executed = append(result.Executed, id)
		default:
			result.Skipped = append(result.Skipped, id)
		}
	}

	result.Duration = time.Since(start)
	return result, nil
}

func (a *BuildAction) wasRebuilt(id string) bool {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.rebuilt[id]
}

func (a *BuildAction) buildTarget(ctx context.Context, node *dag.Node) error {
	target := node.Target
	targetLog := a.log.WithPrefix(target.ID())

	targetLog.Debug("checking cache", logger.String("input_hash_in_progress", "calculating"))

	env := exec.ConfiguredEnv(a.config.RepoRoot(), a.config.Repo(), a.config.Bundles()[target.BundleName], target)
	shouldBuild, inputHash, err := a.validator.ShouldBuild(target, env, a.dependencyHashes(node)...)
	if err != nil {
		targetLog.Warn("cache check failed", logger.Err(err))
		shouldBuild = true
	}
	a.recordHash(target.ID(), inputHash)

	if !shouldBuild {
		a.mu.RLock()
		for _, dep := range node.Deps {
			if a.rebuilt[dep.ID] {
				shouldBuild = true
				targetLog.Debug("dependency was rebuilt", logger.String("dep", dep.ID))
				break
			}
		}
		a.mu.RUnlock()
	}

	targetLog.Debug("cache check complete",
		logger.String("input_hash", inputHash),
		logger.Bool("should_build", shouldBuild),
		logger.Bool("force", a.force))

	if !shouldBuild && !a.force {
		targetLog.Info("skipped (cached)")
		return nil
	}

	if a.store.Delete(target.ID()) {
		a.saveStore(targetLog)
	}

	targetLog.Info("building...")
	buildStart := time.Now()

	err = runTargetCommand(ctx, a.config, target, targetLog.Writer())

	if err != nil {
		targetLog.Error("build failed", logger.Err(err))
		return err
	}

	duration := time.Since(buildStart)

	a.mu.Lock()
	a.rebuilt[target.ID()] = true
	a.mu.Unlock()

	a.store.Set(target.ID(), &builds.Entry{
		InputHash:  inputHash,
		Timestamp:  time.Now(),
		DurationMs: duration.Milliseconds(),
	})

	a.saveStore(targetLog)

	targetLog.Info("completed", logger.Duration("duration", duration))

	return nil
}

func (a *BuildAction) saveStore(log logger.Logger) {
	if err := a.store.Save(); err != nil {
		log.Warn("failed to save cache", logger.Err(err))
	}
}

func (a *BuildAction) recordHash(id string, hash string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.hashes[id] = hash
}

func (a *BuildAction) dependencyHashes(node *dag.Node) []string {
	a.mu.RLock()
	defer a.mu.RUnlock()
	hashes := make([]string, 0, len(node.Deps))
	for _, dep := range node.Deps {
		hashes = append(hashes, dep.ID+"="+a.hashes[dep.ID])
	}
	return hashes
}

func (a *BuildAction) DryRun(targetIDs []string) {
	sorted, err := a.graph.SubgraphFor(targetIDs).TopologicalSort()
	if err != nil {
		a.log.Error("failed to sort targets", logger.Err(err))
		return
	}

	for _, node := range sorted {
		logTargetPlan(a.log, a.config, node.Target)
	}
}
