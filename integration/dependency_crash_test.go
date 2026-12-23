package integration

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	envruntime "github.com/vcwx/rpm/environments/runtime"
	"github.com/vcwx/rpm/environments/runtime/docker"
)

func TestIntegration_UpFailsWhenDependencyCrashesBeforeItIsReady(t *testing.T) {
	t.Parallel()
	shouldSkip(t)
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	cli := docker.NewCLI(docker.Options{
		Project:      fmt.Sprintf("rpm-crash-%d", time.Now().UnixNano()),
		CleanVolumes: true,
	})

	_, err := cli.Up(ctx, "dev", &envruntime.Plan{Dependencies: []envruntime.Dependency{{
		Ref:          "db",
		Name:         "db",
		Image:        "postgres:17",
		ReadinessCmd: `until docker exec "$DOCKER_CONTAINER_NAME" pg_isready; do sleep 0.2; done`,
	}}})

	require.ErrorContains(t, err, "db readiness check failed: container exited with status 1")
	assert.NoError(t, ctx.Err())
}
