package integration

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	envruntime "github.com/vcwx/rpm/environments/runtime"
	"github.com/vcwx/rpm/reload"
)

func TestIntegration_RestartDuringLiveReloadKeepsOneServer(t *testing.T) {
	t.Parallel()
	shouldSkip(t)
	const ref = "app:api_serve"
	restarts := map[string]func(context.Context, *envruntime.Runner, chan<- envruntime.ControlAction) error{
		"restart target": func(_ context.Context, _ *envruntime.Runner, actions chan<- envruntime.ControlAction) error {
			actions <- envruntime.ControlAction{Type: envruntime.ActionRestartTarget, Ref: ref}
			return nil
		},
		"restart all": func(_ context.Context, _ *envruntime.Runner, actions chan<- envruntime.ControlAction) error {
			actions <- envruntime.ControlAction{Type: envruntime.ActionRestartAll}
			return nil
		},
		"public restart": func(ctx context.Context, runner *envruntime.Runner, _ chan<- envruntime.ControlAction) error {
			return runner.Restart(ctx, ref)
		},
	}
	for name, restart := range restarts {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			sink := newDependencyLogSink()
			servers := &serverCounter{ProcessRunner: envruntime.NewShellProcessRunner("/bin/sh", nil, nil)}
			changes := make(chan struct{})
			actions := make(chan envruntime.ControlAction)
			runner := envruntime.NewRunner(envruntime.Options{
				ProcessRunner:  servers,
				ReloadWatcher:  changeWatcher{changes: changes},
				EventSink:      sink,
				ControlActions: actions,
			})
			result := make(chan error, 1)
			go func() {
				result <- runner.Up(ctx, &envruntime.Plan{
					Environment: envruntime.Environment{Name: "dev", LiveReload: envruntime.ReloadPolicy{Enabled: true, Debounce: "10ms"}},
					Targets: []envruntime.TargetProcess{{
						Ref:        ref,
						Command:    `trap "sleep 0.3; exit 0" TERM; echo listening; while :; do sleep 0.02; done`,
						WorkingDir: t.TempDir(),
					}},
					Watches: []envruntime.Watch{{Target: ref, Reload: true, Enabled: true}},
				})
			}()
			waitForEvents := func(eventType string, expected int) {
				t.Helper()
				require.Eventually(t, func() bool {
					count := 0
					for _, event := range sink.snapshot() {
						if event.Type == eventType {
							count++
						}
					}
					return count == expected
				}, 5*time.Second, time.Millisecond)
			}
			waitForEvents(envruntime.EventProcessOutput, 1)
			changes <- struct{}{}
			waitForEvents(envruntime.EventReloadStarted, 1)

			require.NoError(t, restart(ctx, runner, actions))

			waitForEvents(envruntime.EventReloadCompleted, 2)
			assert.False(t, servers.overlapped.Load())
			assert.EqualValues(t, 1, servers.running.Load())
			cancel()
			require.NoError(t, <-result)
			assert.Zero(t, servers.running.Load())
		})
	}
}

type changeWatcher struct {
	changes <-chan struct{}
}

func (w changeWatcher) Watch(ctx context.Context, watches []envruntime.Watch, _ time.Duration, onChange func(reload.Change)) error {
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-w.changes:
			go onChange(reload.Change{Ref: watches[0].Target, Path: "main.go", Received: time.Now()})
		}
	}
}

type serverCounter struct {
	envruntime.ProcessRunner
	running    atomic.Int32
	overlapped atomic.Bool
}

func (c *serverCounter) Start(ctx context.Context, target envruntime.TargetProcess, sink envruntime.EventSink) (envruntime.Process, error) {
	process, err := c.ProcessRunner.Start(ctx, target, sink)
	if err != nil {
		return nil, err
	}
	if c.running.Add(1) > 1 {
		c.overlapped.Store(true)
	}
	return &countedServer{Process: process, running: &c.running}, nil
}

type countedServer struct {
	envruntime.Process
	running *atomic.Int32
	stopped atomic.Bool
}

func (s *countedServer) Stop(ctx context.Context) error {
	err := s.Process.Stop(ctx)
	if s.stopped.CompareAndSwap(false, true) {
		s.running.Add(-1)
	}
	return err
}
