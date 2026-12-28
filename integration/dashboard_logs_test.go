package integration

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	envruntime "github.com/vcwx/rpm/environments/runtime"
	envtui "github.com/vcwx/rpm/environments/tui"
)

type screen struct {
	mu     sync.Mutex
	buffer bytes.Buffer
}

func (s *screen) Write(data []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.buffer.Write(data)
}

func (s *screen) shows(text string) func() bool {
	return func() bool {
		s.mu.Lock()
		defer s.mu.Unlock()
		return bytes.Contains(s.buffer.Bytes(), []byte(text))
	}
}

func TestIntegration_DashboardKeepsEveryLogLine(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	sink := envtui.NewProgramSink()
	keys, keyboard := io.Pipe()
	defer func() { _ = keyboard.Close() }()
	output := &screen{}
	scrolled := make(chan struct{})

	finished := make(chan error, 1)
	go func() {
		finished <- envtui.RunDashboard(ctx, envtui.DashboardConfig{
			Blueprint: "dev",
			Sink:      sink,
			Run: func(runCtx context.Context) error {
				sink.Emit(envruntime.Event{Type: envruntime.EventUnitDeclared, Ref: "api:serve", Bundle: "api", Name: "serve", Kind: "target", Status: "running"})
				for i := range 5000 {
					sink.Emit(envruntime.Event{Type: envruntime.EventProcessOutput, Ref: "api:serve", Line: fmt.Sprintf("request-%04d", i)})
				}
				select {
				case <-scrolled:
				case <-runCtx.Done():
				}
				return nil
			},
			Input:  keys,
			Output: output,
		})
	}()

	require.Eventually(t, output.shows("[api] request-4999"), 5*time.Second, 5*time.Millisecond)
	_, err := keyboard.Write([]byte("g"))
	require.NoError(t, err)
	assert.Eventually(t, output.shows("[api] request-0010"), 5*time.Second, 5*time.Millisecond)
	close(scrolled)
	require.NoError(t, <-finished)
}
