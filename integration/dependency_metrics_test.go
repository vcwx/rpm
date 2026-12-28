package integration

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/vcwx/rpm/environments/metrics"
	"github.com/vcwx/rpm/environments/runtime/docker"
)

func TestIntegration_DependencyMetricsExcludeFileCache(t *testing.T) {
	t.Parallel()
	shouldSkip(t)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	project, container := dependencyContainerProject("metrics")
	plan := dependencyContainerPlan()
	registry := metrics.NewRegistry()
	sampler := metrics.NewSampler(registry)
	cli := docker.NewCLI(docker.Options{Project: project, Metrics: registry})
	defer func() { assert.NoError(t, cli.Down(context.Background(), "dev", plan)) }()

	_, err := cli.Up(ctx, "dev", plan)
	require.NoError(t, err)
	const cached = 200 << 20
	dockerOutput(t, "exec", container, "dd", "if=/dev/zero", "of=/cached", "bs=1M", "count=200")
	dockerOutput(t, "exec", "-d", container, "timeout", "20", "sh", "-c", "while :; do :; done")

	var snapshot metrics.Snapshot
	require.Eventually(t, func() bool {
		snapshot = sampler.Sample(ctx)
		return snapshot.Targets["web"].CPU > 0
	}, 15*time.Second, 200*time.Millisecond)
	assert.Positive(t, snapshot.Targets["web"].MemBytes)
	assert.Less(t, snapshot.Targets["web"].MemBytes, uint64(cached))
	assert.Equal(t, snapshot.Targets["web"], snapshot.Total)

	require.NoError(t, cli.Down(ctx, "dev", plan))
	assert.Empty(t, sampler.Sample(ctx).Targets)
}
