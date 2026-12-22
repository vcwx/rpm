package exec

import (
	"context"
	"os"
	"slices"
	"syscall"

	"github.com/shirou/gopsutil/v4/process"
)

func init() {
	process.EnableBootTimeCache(true)
}

type member struct {
	pid       int
	startedAt int64
}

func identify(pid int) member {
	startedAt, _ := (&process.Process{Pid: int32(pid)}).CreateTime()
	return member{pid: pid, startedAt: startedAt}
}

func (m member) running() bool {
	current := &process.Process{Pid: int32(m.pid)}
	startedAt, err := current.CreateTime()
	if err != nil || startedAt != m.startedAt {
		return false
	}
	status, err := current.Status()
	return err == nil && !slices.Contains(status, process.Zombie)
}

func inGroup(pid int, group int) bool {
	current, err := syscall.Getpgid(pid)
	return err == nil && current == group
}

func ProcessTree(ctx context.Context) (parents map[int]int, children map[int][]int) {
	parents, children = make(map[int]int), make(map[int][]int)
	pids, _ := process.PidsWithContext(ctx)
	for _, pid := range pids {
		if parent, err := (&process.Process{Pid: pid}).PpidWithContext(ctx); err == nil {
			parents[int(pid)] = int(parent)
			children[int(parent)] = append(children[int(parent)], int(pid))
		}
	}
	return parents, children
}

func orphanedInGroup() func(pid int) bool {
	parents, _ := ProcessTree(context.Background())
	group, launcher := syscall.Getpgrp(), os.Getpid()
	for launcher > 0 && inGroup(launcher, group) {
		launcher = parents[launcher]
	}
	return func(pid int) bool {
		return inGroup(pid, group) && !inGroup(parents[pid], group) && parents[pid] != launcher
	}
}

func withDescendants(members []member, isRoot func(pid int) bool) []member {
	parents, children := ProcessTree(context.Background())
	add := func(pid int) {
		if slices.ContainsFunc(members, func(m member) bool { return m.pid == pid }) {
			return
		}
		if found := identify(pid); found.running() {
			members = append(members, found)
		}
	}
	for pid := range parents {
		if isRoot(pid) {
			add(pid)
		}
	}
	for i := 0; i < len(members); i++ {
		for _, child := range children[members[i].pid] {
			add(child)
		}
	}
	return members
}
