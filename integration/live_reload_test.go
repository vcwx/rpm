package integration

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	envruntime "github.com/vcwx/rpm/environments/runtime"
)

func TestIntegration_LiveReloadKeepsEnvironmentRunning(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	dir := t.TempDir()
	sink := newDependencyLogSink()
	runner := envruntime.NewRunner(envruntime.Options{
		ProcessRunner: envruntime.NewShellProcessRunner("/bin/sh", nil, nil),
		ReloadWatcher: envruntime.NewWatcherFactory(),
		EventSink:     sink,
	})
	plan := &envruntime.Plan{
		Environment: envruntime.Environment{Name: "dev", LiveReload: envruntime.ReloadPolicy{Enabled: true, Debounce: "20ms"}},
		Targets:     []envruntime.TargetProcess{{Ref: "app:api_serve", Command: "exec sleep 60", WorkingDir: dir, Reload: true}},
		Watches:     []envruntime.Watch{{Target: "app:api_serve", Roots: []string{dir}, Reload: true, Enabled: true}},
	}
	reloaded := func() bool {
		return eventPosition(sink.snapshot(), func(event envruntime.Event) bool {
			return event.Type == envruntime.EventReloadCompleted && event.Error == ""
		}) != -1
	}
	result := make(chan error, 1)
	go func() { result <- runner.Up(ctx, plan) }()

	require.Eventually(t, func() bool {
		require.NoError(t, os.WriteFile(filepath.Join(dir, "main.go"), []byte(time.Now().String()), 0644))
		return reloaded()
	}, 5*time.Second, 300*time.Millisecond)

	select {
	case err := <-result:
		t.Fatalf("environment stopped after reload: %v", err)
	case <-time.After(300 * time.Millisecond):
	}
	cancel()
	require.NoError(t, <-result)
}
