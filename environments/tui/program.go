package envtui

import (
	"context"
	"io"
	"os"
	"sync"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	zone "github.com/lrstanley/bubblezone"
	"github.com/vcwx/rpm/environments/metrics"
	envruntime "github.com/vcwx/rpm/environments/runtime"
)

type Controller interface {
	Restart(ctx context.Context, ref string) error
	RestartAll(ctx context.Context) error
	Stop()
}

type ProgramSink struct {
	mu       sync.Mutex
	program  *tea.Program
	pending  []envruntime.Event
	flushing bool
}

func NewProgramSink() *ProgramSink {
	return &ProgramSink{}
}

func (s *ProgramSink) Bind(program *tea.Program) {
	s.mu.Lock()
	s.program = program
	s.mu.Unlock()
}

func (s *ProgramSink) Emit(event envruntime.Event) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.program == nil {
		return
	}
	s.pending = append(s.pending, event)
	if !s.flushing {
		s.flushing = true
		go s.flush(s.program)
	}
}

func (s *ProgramSink) flush(program *tea.Program) {
	for {
		s.mu.Lock()
		events := s.pending
		s.pending = nil
		s.flushing = len(events) > 0
		s.mu.Unlock()
		if len(events) == 0 {
			return
		}
		program.Send(eventsMsg(events))
	}
}

type DashboardConfig struct {
	Blueprint  string
	Sink       *ProgramSink
	Controller Controller
	Run        func(ctx context.Context) error
	Input      io.Reader
	Output     io.Writer
	Sampler    metrics.Sampler
}

func RunDashboard(ctx context.Context, cfg DashboardConfig) error {
	zone.NewGlobal()
	defer zone.Close()

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	output := cfg.Output
	if output == nil {
		output = os.Stderr
	}
	model := newDashboardModel(newTheme(output), zone.DefaultManager, cfg.Controller, cfg.Blueprint, true)
	model.ctx = ctx
	model.copyText = func(text string) error { return copyToClipboard(output, text) }

	opts := []tea.ProgramOption{
		tea.WithAltScreen(),
		tea.WithMouseCellMotion(),
		tea.WithContext(ctx),
		tea.WithOutput(output),
	}
	if cfg.Input != nil {
		opts = append(opts, tea.WithInput(cfg.Input))
	}
	program := tea.NewProgram(model, opts...)
	cfg.Sink.Bind(program)

	if cfg.Sampler != nil {
		go sampleMetrics(ctx, program, cfg.Sampler)
	}

	runErr := make(chan error, 1)
	go func() {
		err := cfg.Run(ctx)
		runErr <- err
		program.Send(runnerDoneMsg{err: err})
	}()

	_, uiErr := program.Run()
	cancel()
	if err := <-runErr; err != nil {
		return err
	}
	return uiErr
}

func sampleMetrics(ctx context.Context, program *tea.Program, sampler metrics.Sampler) {
	ticker := time.NewTicker(metricsInterval)
	defer ticker.Stop()
	program.Send(metricsMsg{snapshot: sampler.Sample(ctx)})
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			program.Send(metricsMsg{snapshot: sampler.Sample(ctx)})
		}
	}
}
