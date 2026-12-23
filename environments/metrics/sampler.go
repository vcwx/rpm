package metrics

import (
	"context"
	"maps"
	"runtime"
	"slices"
	"sync"
	"time"

	"github.com/shirou/gopsutil/v4/process"
	rpmexec "github.com/vcwx/rpm/exec"
)

type processUsage struct {
	memBytes   uint64
	cpuSeconds float64
}

type processSampler struct {
	registry *Registry
	usage    func(ctx context.Context, pids []int32) map[int32]processUsage
	now      func() time.Time
	cores    int

	mu       sync.Mutex
	prevWall time.Time
	prevCPU  map[string]float64
	prevPID  map[string]int32
}

func NewSampler(registry *Registry) Sampler {
	return &processSampler{
		registry: registry,
		usage:    processTreeUsage,
		now:      time.Now,
		cores:    runtime.NumCPU(),
		prevCPU:  make(map[string]float64),
		prevPID:  make(map[string]int32),
	}
}

func (s *processSampler) Sample(ctx context.Context) Snapshot {
	pids := s.registry.snapshot()
	now := s.now()

	s.mu.Lock()
	defer s.mu.Unlock()

	elapsed := now.Sub(s.prevWall).Seconds()
	first := s.prevWall.IsZero()
	cores := s.cores
	if cores < 1 {
		cores = 1
	}

	snapshot := Snapshot{Targets: make(map[string]Sample, len(pids))}
	nextCPU := make(map[string]float64, len(pids))
	nextPID := make(map[string]int32, len(pids))

	usage := s.usage(ctx, slices.Collect(maps.Values(pids)))
	for ref, pid := range pids {
		used, ok := usage[pid]
		if !ok {
			continue
		}
		nextCPU[ref] = used.cpuSeconds
		nextPID[ref] = pid

		percent := 0.0
		if !first && elapsed > 0 && s.prevPID[ref] == pid {
			if prev, seen := s.prevCPU[ref]; seen {
				if delta := used.cpuSeconds - prev; delta > 0 {
					percent = delta / elapsed / float64(cores) * 100
				}
			}
		}

		sample := Sample{CPU: percent, MemBytes: used.memBytes}
		snapshot.Targets[ref] = sample
		snapshot.Total.CPU += percent
		snapshot.Total.MemBytes += used.memBytes
	}

	s.prevCPU = nextCPU
	s.prevPID = nextPID
	s.prevWall = now
	return snapshot
}

func processTreeUsage(ctx context.Context, roots []int32) map[int32]processUsage {
	usage := make(map[int32]processUsage, len(roots))
	if len(roots) == 0 {
		return usage
	}
	parents, children := rpmexec.ProcessTree(ctx)
	for _, root := range roots {
		if _, running := parents[int(root)]; !running {
			continue
		}
		var used processUsage
		for tree := []int{int(root)}; len(tree) > 0; {
			current := &process.Process{Pid: int32(tree[0])}
			tree = append(tree[1:], children[tree[0]]...)
			if info, err := current.MemoryInfoWithContext(ctx); err == nil && info != nil {
				used.memBytes += info.RSS
			}
			if times, err := current.TimesWithContext(ctx); err == nil && times != nil {
				used.cpuSeconds += times.User + times.System
			}
		}
		usage[root] = used
	}
	return usage
}
