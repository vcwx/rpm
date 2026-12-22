package integration

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	envruntime "github.com/vcwx/rpm/environments/runtime"
	"github.com/vcwx/rpm/environments/runtime/docker"
)

func TestUpStopsStartedContainersTogetherWhenStartupFails(t *testing.T) {
	t.Parallel()
	shouldSkip(t)
	backend := &simultaneousStopBackend{
		recordingBackend: &recordingBackend{ensureErrs: map[string]error{"rpm-dev-broken": assert.AnError}},
		failures:         map[string]error{"rpm-dev-cache": assert.AnError},
	}
	backend.stopping.Add(2)
	runner := docker.NewCLI(docker.Options{Backend: backend})

	_, err := runner.Up(context.Background(), "dev", &envruntime.Plan{Dependencies: []envruntime.Dependency{
		{Ref: "cache", Name: "cache", Image: "cache:1"},
		{Ref: "database", Name: "database", Image: "database:1"},
		{Ref: "broken", Name: "broken", Image: "broken:1"},
	}})

	require.ErrorIs(t, err, assert.AnError)
	assert.EqualValues(t, 2, backend.overlapping.Load())
	assert.Equal(t, []string{
		"network rpm-dev",
		"run rpm-dev-cache",
		"run rpm-dev-database",
		"ensure rpm-dev-broken",
		"remove-container rpm-dev-database",
		"remove-container rpm-dev-cache",
		"remove-network rpm-dev",
	}, backend.calls)
}

type simultaneousStopBackend struct {
	*recordingBackend
	stopping    sync.WaitGroup
	overlapping atomic.Int32
	failures    map[string]error
}

func (b *simultaneousStopBackend) StopContainer(_ context.Context, name string) error {
	b.stopping.Done()
	together := make(chan struct{})
	go func() {
		b.stopping.Wait()
		close(together)
	}()
	select {
	case <-together:
		b.overlapping.Add(1)
		return b.failures[name]
	case <-time.After(5 * time.Second):
		return context.DeadlineExceeded
	}
}
