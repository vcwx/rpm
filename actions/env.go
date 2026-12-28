package actions

import (
	"context"
	"io"
	"os"
	"slices"
	"strings"

	"github.com/vcwx/rpm/config"
	envconfig "github.com/vcwx/rpm/environments/config"
	"github.com/vcwx/rpm/environments/metrics"
	envruntime "github.com/vcwx/rpm/environments/runtime"
	runtimedocker "github.com/vcwx/rpm/environments/runtime/docker"
	envspec "github.com/vcwx/rpm/environments/spec"
	envtui "github.com/vcwx/rpm/environments/tui"
	"github.com/vcwx/rpm/models"
)

type EnvAction struct {
	config *config.Config
	out    io.Writer
	err    io.Writer
}

func NewEnvAction(cfg *config.Config, out io.Writer, err io.Writer) *EnvAction {
	return &EnvAction{config: cfg, out: out, err: err}
}

type EnvUpOptions struct {
	Blueprint      string
	NoDeps         bool
	NoReload       bool
	NonInteractive bool
	LogDestination io.Writer
}

func (a *EnvAction) Up(ctx context.Context, opts EnvUpOptions) error {
	plan, err := a.loadPlan(opts.Blueprint)
	if err != nil {
		return err
	}

	controlActions := make(chan envruntime.ControlAction, 16)

	var sink envruntime.EventSink = envruntime.NewLineEventSink(a.out, a.err)
	progSink := (*envtui.ProgramSink)(nil)
	if !opts.NonInteractive {
		progSink = envtui.NewProgramSink()
		sink = progSink
	}
	if opts.LogDestination != nil {
		fileSink := envruntime.NewLineEventSink(opts.LogDestination, opts.LogDestination)
		sink = envruntime.NewSourceEventSink(plan.Environment.Name, sink, fileSink)
	}

	shellRunner := envruntime.NewShellProcessRunner(a.config.Repo().Shell, a.out, a.err).WithStop(a.config.Repo().Stop)
	var processRunner envruntime.ProcessRunner = shellRunner
	var registry *metrics.Registry
	var sampler metrics.Sampler
	if !opts.NonInteractive {
		registry = metrics.NewRegistry()
		processRunner = metrics.NewProcessRunner(processRunner, registry)
		sampler = metrics.NewSampler(registry)
	}

	runner := envruntime.NewRunner(envruntime.Options{
		ProcessRunner:    processRunner,
		ReadinessRunner:  shellRunner,
		DependencyRunner: a.dockerCLI(sink, registry),
		ReloadWatcher:    envruntime.NewWatcherFactory(),
		EventSink:        sink,
		Stop:             a.config.Repo().Stop,
		ControlActions:   controlActions,
		NoDeps:           opts.NoDeps,
		NoReload:         opts.NoReload,
		Interactive:      !opts.NonInteractive,
	})
	if opts.NonInteractive {
		return runner.Up(ctx, plan)
	}
	return envtui.RunDashboard(ctx, envtui.DashboardConfig{
		Blueprint:  plan.Environment.Name,
		Sink:       progSink,
		Controller: controlSender{actions: controlActions, stop: runner.Stop},
		Run:        func(runCtx context.Context) error { return runner.Up(runCtx, plan) },
		Input:      os.Stdin,
		Output:     stderrOrDefault(a.err),
		Sampler:    sampler,
	})
}

type controlSender struct {
	actions chan<- envruntime.ControlAction
	stop    func()
}

func (s controlSender) Restart(_ context.Context, ref string) error {
	s.actions <- envruntime.ControlAction{Type: envruntime.ActionRestartTarget, Ref: ref}
	return nil
}

func (s controlSender) RestartAll(context.Context) error {
	s.actions <- envruntime.ControlAction{Type: envruntime.ActionRestartAll}
	return nil
}

func (s controlSender) Stop() {
	s.stop()
}

type EnvDownOptions struct {
	Blueprint string
}

func stderrOrDefault(w io.Writer) io.Writer {
	if w != nil {
		return w
	}
	return os.Stderr
}

func (a *EnvAction) Down(ctx context.Context, opts EnvDownOptions) error {
	plan, err := a.loadPlan(opts.Blueprint)
	if err != nil {
		return err
	}

	runner := envruntime.NewRunner(envruntime.Options{
		DependencyRunner: a.dockerCLI(nil, nil),
		EventSink:        envruntime.NewLineEventSink(a.out, a.err),
	})
	return runner.Down(ctx, plan)
}

type EnvPruneOptions struct {
	Blueprint string
	All       bool
}

func (a *EnvAction) Prune(ctx context.Context, opts EnvPruneOptions) error {
	return a.dockerCLI(nil, nil).Prune(ctx, opts.Blueprint, opts.All)
}

func (a *EnvAction) dockerCLI(sink envruntime.EventSink, registry *metrics.Registry) *runtimedocker.CLI {
	repo := a.config.Repo()
	return runtimedocker.NewCLI(runtimedocker.Options{
		Project:      repo.Project.Name,
		CacheDir:     a.config.CacheDir(),
		EventSink:    sink,
		Metrics:      registry,
		Shell:        repo.Shell,
		Stop:         repo.Stop,
		CleanVolumes: *repo.Env.CleanVolumes,
	})
}

func (a *EnvAction) loadPlan(name string) (*envruntime.Plan, error) {
	blueprint, err := envconfig.LoadBlueprint(a.config, name)
	if err != nil {
		return nil, err
	}
	resolved, err := envspec.Resolve(a.config, expandRepoRoot(blueprint, a.config.RepoRoot()))
	if err != nil {
		return nil, err
	}
	return resolvedPlan(resolved), nil
}

func expandRepoRoot(blueprint *models.EnvironmentBlueprint, repoRoot string) *models.EnvironmentBlueprint {
	next := *blueprint
	next.Variables = expandMap(blueprint.Variables, repoRoot)
	next.Targets = slices.Clone(blueprint.Targets)
	for i := range next.Targets {
		next.Targets[i].Env = expandMap(next.Targets[i].Env, repoRoot)
	}
	return &next
}

func resolvedPlan(env *envspec.ResolvedEnvironment) *envruntime.Plan {
	plan := &envruntime.Plan{
		Environment: envruntime.Environment{
			Name:      env.Name,
			Variables: envVarMap(env.Variables),
			LiveReload: envruntime.ReloadPolicy{
				Enabled:  env.ReloadPolicy.Enabled,
				Debounce: env.ReloadPolicy.Debounce,
			},
		},
		BeforeTargets: blockingTargets(env.BeforeTargets),
		DepTargets:    blockingTargets(env.DepTargets),
	}
	for _, dep := range env.Dependencies {
		plan.Dependencies = append(plan.Dependencies, envruntime.Dependency{
			Ref:          dep.Ref,
			Name:         dep.Name,
			Image:        dep.Image,
			Env:          envVarMap(dep.Env),
			Ports:        append([]string{}, dep.Ports...),
			Volumes:      append([]string{}, dep.Volumes...),
			ReadinessCmd: dep.ReadinessCmd,
			StopTimeout:  dep.StopTimeout,
		})
	}
	for _, target := range env.Targets {
		plan.Targets = append(plan.Targets, envruntime.TargetProcess{
			Ref:          target.Ref,
			Command:      target.Command,
			WorkingDir:   target.WorkingDir,
			ReadinessCmd: target.ReadinessCmd,
			Env:          envVarMap(target.ExplicitEnv),
			BaseEnv:      envVarMap(target.BaseEnv),
			DotenvEnv:    envVarMap(target.DotenvEnv),
			DotenvFiles:  append([]string{}, target.Dotenv.Files...),
			Reload:       target.Reload,
		})
		plan.Watches = append(plan.Watches, envruntime.Watch{
			Target:  target.Ref,
			Roots:   append([]string{}, target.Watch.Roots...),
			Ignore:  append([]string{}, target.Watch.Ignore...),
			Reload:  target.Watch.Reload,
			Enabled: target.Watch.Enabled,
		})
	}
	for _, unit := range env.RuntimeUnits {
		plan.RunOrder = append(plan.RunOrder, unit.Id)
	}
	return plan
}

func blockingTargets(targets []envspec.BeforeTarget) []envruntime.TargetProcess {
	processes := make([]envruntime.TargetProcess, 0, len(targets))
	for _, target := range targets {
		processes = append(processes, envruntime.TargetProcess{
			Ref:         target.Ref,
			Command:     target.Command,
			WorkingDir:  target.WorkingDir,
			Env:         envVarMap(target.Env),
			DotenvEnv:   envVarMap(target.DotenvEnv),
			DotenvFiles: append([]string{}, target.Dotenv.Files...),
		})
	}
	return processes
}

func envVarMap(values []envspec.EnvVar) map[string]string {
	if len(values) == 0 {
		return map[string]string{}
	}
	result := make(map[string]string, len(values))
	for _, value := range values {
		result[value.Name] = value.Value
	}
	return result
}

func expandMap(values map[string]string, repoRoot string) map[string]string {
	next := make(map[string]string, len(values))
	for key, value := range values {
		next[key] = strings.ReplaceAll(value, "${REPO_ROOT}", repoRoot)
	}
	return next
}
