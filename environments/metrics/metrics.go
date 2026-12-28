package metrics

import (
	"context"
	"maps"
	"sync"
)

type Sample struct {
	CPU      float64
	MemBytes uint64
}

type Snapshot struct {
	Targets map[string]Sample
	Total   Sample
}

func (s *Snapshot) add(ref string, sample Sample) {
	s.Targets[ref] = sample
	s.Total.CPU += sample.CPU
	s.Total.MemBytes += sample.MemBytes
}

type Sampler interface {
	Sample(ctx context.Context) Snapshot
}

type Registry struct {
	mu      sync.Mutex
	pids    map[string]int32
	samples map[string]Sample
}

func NewRegistry() *Registry {
	return &Registry{pids: make(map[string]int32), samples: make(map[string]Sample)}
}

func (r *Registry) Record(ref string, sample Sample) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.samples[ref] = sample
}

func (r *Registry) Remove(ref string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.samples, ref)
}

func (r *Registry) recorded() map[string]Sample {
	r.mu.Lock()
	defer r.mu.Unlock()
	return maps.Clone(r.samples)
}

func (r *Registry) track(ref string, pid int32) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.pids[ref] = pid
}

func (r *Registry) forget(ref string, pid int32) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.pids[ref] == pid {
		delete(r.pids, ref)
	}
}

func (r *Registry) snapshot() map[string]int32 {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make(map[string]int32, len(r.pids))
	for ref, pid := range r.pids {
		out[ref] = pid
	}
	return out
}
