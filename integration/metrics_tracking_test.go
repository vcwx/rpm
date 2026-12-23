package integration

import (
	"context"
	"io"
	"os/exec"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/vcwx/rpm/environments/metrics"
	envruntime "github.com/vcwx/rpm/environments/runtime"
)

type busyProcessRunner struct {
	envruntime.ProcessRunner
}

func (r busyProcessRunner) Start(ctx context.Context, target envruntime.TargetProcess, sink envruntime.EventSink) (envruntime.Process, error) {
	if err := exec.CommandContext(ctx, "sleep", "5").Start(); err != nil {
		return nil, err
	}
	return r.ProcessRunner.Start(ctx, target, sink)
}

func TestMetricsSamplerTracksTargetsStartedAlongsideOtherProcesses(t *testing.T) {
	shouldSkip(t)

	registry := metrics.NewRegistry()
	runner := metrics.NewProcessRunner(busyProcessRunner{envruntime.NewShellProcessRunner("/bin/sh", io.Discard, io.Discard)}, registry)
	process, err := runner.Start(t.Context(), envruntime.TargetProcess{Ref: "metrics:busy", Command: "exec sleep 5"}, nil)
	require.NoError(t, err)
	defer func() { _ = process.Stop(context.Background()) }()

	assert.Positive(t, metrics.NewSampler(registry).Sample(t.Context()).Targets["metrics:busy"].MemBytes)
}
