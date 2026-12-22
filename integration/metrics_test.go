package integration

import (
	"context"
	"fmt"
	"io"
	"runtime"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/vcwx/rpm/environments/metrics"
	envruntime "github.com/vcwx/rpm/environments/runtime"
)

func TestMetricsSamplerReportsProcessUsage(t *testing.T) {
	shouldSkip(t)

	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skipf("process metrics unsupported on %s", runtime.GOOS)
	}

	registry := metrics.NewRegistry()
	runner := metrics.NewProcessRunner(envruntime.NewShellProcessRunner("/bin/sh", io.Discard, io.Discard), registry)
	sampler := metrics.NewSampler(registry)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	target := envruntime.TargetProcess{Ref: "metrics:probe", Command: "sleep 5"}
	process, err := runner.Start(ctx, target, nil)
	require.NoError(t, err)
	defer func() { _ = process.Stop(context.Background()) }()

	var snapshot metrics.Snapshot
	require.Eventually(t, func() bool {
		snapshot = sampler.Sample(ctx)
		sample, ok := snapshot.Targets[target.Ref]
		return ok && sample.MemBytes > 0
	}, 5*time.Second, 100*time.Millisecond, "sampler should report memory for the started target")

	assert.Equal(t, snapshot.Targets[target.Ref].MemBytes, snapshot.Total.MemBytes,
		"total memory should equal the single target's memory")
}

func TestMetricsSamplerCountsEveryDescendantOfATarget(t *testing.T) {
	shouldSkip(t)

	registry := metrics.NewRegistry()
	runner := metrics.NewProcessRunner(envruntime.NewShellProcessRunner("/bin/sh", io.Discard, io.Discard), registry)
	sampler := metrics.NewSampler(registry)
	start := func(ref string, command string) {
		process, err := runner.Start(context.Background(), envruntime.TargetProcess{Ref: ref, Command: command}, nil)
		require.NoError(t, err)
		t.Cleanup(func() { _ = process.Stop(context.Background()) })
	}
	const memory = 20_000_000
	command := fmt.Sprintf("memory=$(head -c %d /dev/zero | tr '\\0' x); sleep 30", memory)
	for range 2 {
		command = "(trap 'kill $!' TERM; " + command + " & wait)"
	}
	start("metrics:idle", "exec sleep 30")
	start("metrics:tree", "trap 'kill $!' TERM; "+command+" & wait")

	require.Eventually(t, func() bool {
		targets := sampler.Sample(t.Context()).Targets
		return targets["metrics:idle"].MemBytes > 0 && targets["metrics:tree"].MemBytes > memory
	}, 10*time.Second, 100*time.Millisecond)
	assert.Less(t, sampler.Sample(t.Context()).Targets["metrics:idle"].MemBytes, uint64(memory))
}
