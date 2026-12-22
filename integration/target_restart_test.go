package integration

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	envruntime "github.com/vcwx/rpm/environments/runtime"
)

func TestIntegration_RestartActionRestartsTargetWithoutLiveReload(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	actions := make(chan envruntime.ControlAction)
	sink := newDependencyLogSink()
	runner := envruntime.NewRunner(envruntime.Options{
		ProcessRunner:  envruntime.NewShellProcessRunner("/bin/sh", nil, nil),
		EventSink:      sink,
		ControlActions: actions,
	})
	plan := &envruntime.Plan{
		Environment: envruntime.Environment{Name: "dev"},
		Targets:     []envruntime.TargetProcess{{Ref: "app:api_serve", Command: "exec sleep 60", WorkingDir: t.TempDir()}},
	}
	starts := func() int {
		count := 0
		for _, event := range sink.snapshot() {
			if event.Type == envruntime.EventProcessStarted {
				count++
			}
		}
		return count
	}
	result := make(chan error, 1)
	go func() { result <- runner.Up(ctx, plan) }()

	for restarts, action := range []envruntime.ControlAction{
		{Type: envruntime.ActionRestartTarget, Ref: "app:api_serve"},
		{Type: envruntime.ActionRestartAll},
	} {
		actions <- action
		require.Eventually(t, func() bool { return starts() == restarts+2 }, 5*time.Second, 10*time.Millisecond)
	}

	cancel()
	require.NoError(t, <-result)
}
