package integration

import (
	"context"
	"os/exec"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	envruntime "github.com/vcwx/rpm/environments/runtime"
	"github.com/vcwx/rpm/environments/runtime/docker"
)

func TestIntegration_DownLetsDependenciesSaveTheirData(t *testing.T) {
	t.Parallel()
	shouldSkip(t)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	project := "rpm-stop-" + strconv.FormatInt(time.Now().UnixNano(), 36)
	volume := project + "-data"
	cli := docker.NewCLI(docker.Options{Project: project, VolumeNamer: fixedVolumeNamer{
		names: map[string]string{"dev|redis|/data": volume},
	}})
	plan := func(readiness string) *envruntime.Plan {
		return &envruntime.Plan{Dependencies: []envruntime.Dependency{{
			Ref:          "redis",
			Name:         "redis",
			Image:        "redis:7",
			Volumes:      []string{"/data"},
			ReadinessCmd: "until docker exec $DOCKER_CONTAINER_NAME redis-cli ping; do sleep 0.1; done; " + readiness,
		}}}
	}
	defer func() {
		assert.NoError(t, cli.Down(context.Background(), "dev", plan("")))
		assert.NoError(t, exec.Command("docker", "volume", "rm", "-f", volume).Run())
	}()

	_, err := cli.Up(ctx, "dev", plan("docker exec $DOCKER_CONTAINER_NAME redis-cli set saved yes"))
	require.NoError(t, err)
	require.NoError(t, cli.Down(ctx, "dev", plan("")))

	_, err = cli.Up(ctx, "dev", plan(`test "$(docker exec $DOCKER_CONTAINER_NAME redis-cli get saved)" = yes`))

	require.NoError(t, err)
}
