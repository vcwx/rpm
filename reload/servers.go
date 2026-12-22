package reload

import (
	"context"
	"errors"
	"sync"
	"time"
)

var errClosed = errors.New("servers are shutting down")

type Server struct {
	Ref   string
	Build func() (finishedAt time.Time, err error)
	Stop  func(ctx context.Context)
	Start func() error
}

type Servers struct {
	stopTimeout time.Duration
	mu          sync.Mutex
	finished    *sync.Cond
	restarts    map[string]*restarts
	running     int
	closed      bool
}

type restarts struct {
	turn      chan struct{}
	startedAt time.Time
}

func NewServers(stopTimeout time.Duration) *Servers {
	s := &Servers{stopTimeout: stopTimeout, restarts: make(map[string]*restarts)}
	s.finished = sync.NewCond(&s.mu)
	return s
}

func (s *Servers) Reload(ctx context.Context, server Server, changedAt time.Time) error {
	return s.run(ctx, server.Ref, func(previous *restarts) error {
		if server.Build != nil {
			builtAt, err := server.Build()
			if err != nil {
				return err
			}
			if builtAt.After(changedAt) {
				changedAt = builtAt
			}
		}
		if previous.startedAt.After(changedAt) {
			return nil
		}
		return s.replace(ctx, server, previous)
	})
}

func (s *Servers) Restart(ctx context.Context, server Server) error {
	return s.run(ctx, server.Ref, func(previous *restarts) error {
		return s.replace(ctx, server, previous)
	})
}

func (s *Servers) Idle(condition func() bool) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.running == 0 && condition()
}

func (s *Servers) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed = true
	for s.running > 0 {
		s.finished.Wait()
	}
}

func (s *Servers) replace(ctx context.Context, server Server, previous *restarts) error {
	stopCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), s.stopTimeout)
	defer cancel()
	server.Stop(stopCtx)
	startedAt := time.Now()
	if err := server.Start(); err != nil {
		return err
	}
	previous.startedAt = startedAt
	return nil
}

func (s *Servers) run(ctx context.Context, ref string, restart func(previous *restarts) error) error {
	previous, err := s.enter(ref)
	if err != nil {
		return err
	}
	defer s.leave()
	select {
	case previous.turn <- struct{}{}:
		defer func() { <-previous.turn }()
	case <-ctx.Done():
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return restart(previous)
}

func (s *Servers) enter(ref string) (*restarts, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil, errClosed
	}
	if s.restarts[ref] == nil {
		s.restarts[ref] = &restarts{turn: make(chan struct{}, 1)}
	}
	s.running++
	return s.restarts[ref], nil
}

func (s *Servers) leave() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.running--
	s.finished.Broadcast()
}
