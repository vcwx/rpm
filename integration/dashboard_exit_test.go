package integration

import (
	"context"
	"io"
	"testing"
	"testing/iotest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	envtui "github.com/vcwx/rpm/environments/tui"
)

func TestIntegration_DashboardFailureStopsEnvironment(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	stopped := make(chan struct{})

	err := envtui.RunDashboard(ctx, envtui.DashboardConfig{
		Blueprint: "dev",
		Sink:      envtui.NewProgramSink(),
		Run: func(runCtx context.Context) error {
			<-runCtx.Done()
			close(stopped)
			return nil
		},
		Input:  iotest.ErrReader(assert.AnError),
		Output: io.Discard,
	})

	require.ErrorIs(t, err, assert.AnError)
	assert.NoError(t, ctx.Err())
	<-stopped
}
