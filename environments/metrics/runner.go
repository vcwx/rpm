package metrics

import (
	"context"

	envruntime "github.com/vcwx/rpm/environments/runtime"
)

type trackingRunner struct {
	inner    envruntime.ProcessRunner
	registry *Registry
}

func NewProcessRunner(inner envruntime.ProcessRunner, registry *Registry) envruntime.ProcessRunner {
	return &trackingRunner{inner: inner, registry: registry}
}

func (r *trackingRunner) Start(ctx context.Context, target envruntime.TargetProcess, sink envruntime.EventSink) (envruntime.Process, error) {
	proc, err := r.inner.Start(ctx, target, sink)
	if err != nil {
		return nil, err
	}
	local, ok := proc.(interface{ PID() int })
	if !ok {
		return proc, nil
	}
	pid := int32(local.PID())
	r.registry.track(target.Ref, pid)
	return &trackedProcess{Process: proc, registry: r.registry, ref: target.Ref, pid: pid}, nil
}

type trackedProcess struct {
	envruntime.Process
	registry *Registry
	ref      string
	pid      int32
}

func (p *trackedProcess) Wait() error {
	err := p.Process.Wait()
	p.registry.forget(p.ref, p.pid)
	return err
}
