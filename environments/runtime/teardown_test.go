package runtime_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	envruntime "github.com/vcwx/rpm/environments/runtime"
	"github.com/vcwx/rpm/reload"
)

func TestUpFinishesTeardownWhenInterrupted(t *testing.T) {
	tests := []struct {
		name         string
		waitErrs     map[string]error
		readinessErr error
	}{
		{name: "after a before target fails", waitErrs: map[string]error{"api:migrate": assert.AnError}},
		{name: "after a readiness check fails", readinessErr: assert.AnError},
		{name: "after a target crashes", waitErrs: map[string]error{"api:worker": assert.AnError}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			processes := &fakeProcessRunner{blockRefs: map[string]bool{"api:serve": true}, waitErrs: tt.waitErrs}
			deps := &fakeDependencyRunner{}
			plan := testPlan()
			plan.BeforeTargets = []envruntime.TargetProcess{{Ref: "api:migrate", Command: "migrate"}}
			plan.Targets = []envruntime.TargetProcess{
				{Ref: "api:serve", Command: "serve", ReadinessCmd: "check"},
				{Ref: "api:worker", Command: "work"},
			}
			plan.RunOrder = []string{"api:serve", "api:worker"}
			runner := envruntime.NewRunner(envruntime.Options{
				ProcessRunner:    interruptedProcessRunner{fakeProcessRunner: processes, interrupt: cancel},
				ReadinessRunner:  &fakeReadinessRunner{errs: map[string]error{"api:serve": tt.readinessErr}},
				DependencyRunner: interruptedDependencyRunner{fakeDependencyRunner: deps, interrupt: cancel},
				NoReload:         true,
			})

			_ = runner.Up(ctx, plan)

			assert.Equal(t, 1, deps.downCalls)
			assert.NoError(t, deps.downCtxErr)
			for _, stopCtxErr := range processes.stopContextErrs("api:serve") {
				assert.NoError(t, stopCtxErr)
			}
		})
	}
}

func TestUpFinishesTeardownWhenInterruptedAfterTargetsComplete(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	deps := &fakeDependencyRunner{}
	runner := envruntime.NewRunner(envruntime.Options{
		ProcessRunner:    &fakeProcessRunner{},
		DependencyRunner: interruptedDependencyRunner{fakeDependencyRunner: deps, interrupt: cancel},
		NoReload:         true,
	})

	require.NoError(t, runner.Up(ctx, testPlan()))

	assert.Equal(t, 1, deps.downCalls)
	assert.NoError(t, deps.downCtxErr)
}

func TestUpKeepsDependenciesUntilReloadingTargetHasStopped(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	processes := &slowStopProcessRunner{
		fakeProcessRunner: &fakeProcessRunner{block: true},
		stopping:          make(chan struct{}, 1),
		release:           make(chan struct{}),
	}
	down := make(chan struct{})
	runner := envruntime.NewRunner(envruntime.Options{
		ProcessRunner:    processes,
		DependencyRunner: interruptedDependencyRunner{fakeDependencyRunner: &fakeDependencyRunner{}, interrupt: func() { close(down) }},
		ReloadWatcher:    detachedWatcher{},
	})
	done := make(chan error, 1)
	go func() { done <- runner.Up(ctx, testPlan()) }()
	<-processes.stopping

	cancel()

	select {
	case <-down:
		t.Error("dependencies stopped before the reloading target")
	case <-time.After(100 * time.Millisecond):
	}
	close(processes.release)
	require.NoError(t, <-done)
	<-down
	assert.Equal(t, []string{"api:serve"}, processes.startedRefs())
}

type interruptedProcessRunner struct {
	*fakeProcessRunner
	interrupt func()
}

func (r interruptedProcessRunner) Start(ctx context.Context, target envruntime.TargetProcess, sink envruntime.EventSink) (envruntime.Process, error) {
	process, err := r.fakeProcessRunner.Start(ctx, target, sink)
	return &interruptedProcess{Process: process, interrupt: r.interrupt}, err
}

type interruptedProcess struct {
	envruntime.Process
	interrupt func()
}

func (p *interruptedProcess) Stop(ctx context.Context) error {
	p.interrupt()
	return p.Process.Stop(ctx)
}

type interruptedDependencyRunner struct {
	*fakeDependencyRunner
	interrupt func()
}

func (r interruptedDependencyRunner) Down(ctx context.Context, blueprint string, plan *envruntime.Plan) error {
	r.interrupt()
	return r.fakeDependencyRunner.Down(ctx, blueprint, plan)
}

type slowStopProcessRunner struct {
	*fakeProcessRunner
	stopping chan struct{}
	release  chan struct{}
}

func (r *slowStopProcessRunner) Start(ctx context.Context, target envruntime.TargetProcess, sink envruntime.EventSink) (envruntime.Process, error) {
	process, err := r.fakeProcessRunner.Start(ctx, target, sink)
	return &interruptedProcess{Process: process, interrupt: func() {
		select {
		case r.stopping <- struct{}{}:
		default:
		}
		<-r.release
	}}, err
}

type detachedWatcher struct{}

func (detachedWatcher) Watch(ctx context.Context, watches []envruntime.Watch, _ time.Duration, onChange func(reload.Change)) error {
	go onChange(reload.Change{Ref: watches[0].Target, Path: "main.go", Received: time.Now()})
	<-ctx.Done()
	return nil
}
