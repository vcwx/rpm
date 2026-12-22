package integration

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	envruntime "github.com/vcwx/rpm/environments/runtime"
	"github.com/vcwx/rpm/environments/runtime/docker"
)

func TestUpWaitsForEachDependencyBeforeStartingTheNext(t *testing.T) {
	t.Parallel()
	shouldSkip(t)
	backend := &recordingBackend{}
	runner := docker.NewCLI(docker.Options{Backend: backend, ReadinessRunner: orderedReadinessRunner{backend: backend}})

	_, err := runner.Up(context.Background(), "dev", &envruntime.Plan{Dependencies: []envruntime.Dependency{
		{Ref: "database", Name: "database", Image: "database:1", ReadinessCmd: "check"},
		{Ref: "api", Name: "api", Image: "api:1", ReadinessCmd: "check"},
	}})

	require.NoError(t, err)
	assert.Equal(t, []string{
		"network rpm-dev",
		"run rpm-dev-database",
		"ready rpm-dev-database",
		"run rpm-dev-api",
		"ready rpm-dev-api",
	}, backend.calls)
}

func TestUpDoesNotStartLaterDependenciesWhenOneFails(t *testing.T) {
	t.Parallel()
	shouldSkip(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	backend := &recordingBackend{}
	runner := docker.NewCLI(docker.Options{Backend: backend})

	_, err := runner.Up(ctx, "dev", &envruntime.Plan{Dependencies: []envruntime.Dependency{
		{Ref: "broken", Name: "broken", Image: "broken:1", ReadinessCmd: "exit 3"},
		{Ref: "slow", Name: "slow", Image: "slow:1", ReadinessCmd: "exec sleep 60"},
	}})

	require.ErrorContains(t, err, "broken readiness check failed")
	assert.NoError(t, ctx.Err())
	assert.Equal(t, []string{
		"network rpm-dev",
		"run rpm-dev-broken",
		"remove-container rpm-dev-broken",
		"remove-network rpm-dev",
	}, backend.calls)
}

type orderedReadinessRunner struct {
	backend *recordingBackend
}

func (r orderedReadinessRunner) Run(_ context.Context, _ string, _ string, env map[string]string) error {
	r.backend.calls = append(r.backend.calls, "ready "+env["DOCKER_CONTAINER_NAME"])
	return nil
}
