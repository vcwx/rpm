package exec

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/shirou/gopsutil/v4/process"
	"github.com/vcwx/rpm/config"
)

const (
	killGracePeriod = time.Second
	minPollInterval = 5 * time.Millisecond
	maxPollInterval = 100 * time.Millisecond
)

type Process struct {
	ctx       context.Context
	cmd       *exec.Cmd
	ownGroup  bool
	limits    config.StopConfig
	leader    member
	output    outputPipes
	survivors []member
	exited    chan struct{}
	exitErr   error
	drained   chan struct{}
	done      chan struct{}
	err       error
	stopOnce  sync.Once
	stopped   chan struct{}
	grace     context.Context
	endGrace  context.CancelFunc
}

func StartProcess(ctx context.Context, command string, opts *ShellOptions) (*Process, error) {
	return startProcess(ctx, command, opts, true)
}

func StartForegroundProcess(ctx context.Context, command string, opts *ShellOptions) (*Process, error) {
	return startProcess(ctx, command, opts, !hasTerminal())
}

func startProcess(ctx context.Context, command string, opts *ShellOptions, ownGroup bool) (*Process, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	shell := strings.Fields(opts.Shell)
	if len(shell) == 0 {
		shell = []string{"/bin/sh"}
	}
	cmd := exec.Command(shell[0], append(shell[1:], "-c", command)...)
	cmd.Dir = opts.WorkDir
	cmd.Env = opts.Env
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: ownGroup}
	started := &Process{
		ctx:      ctx,
		cmd:      cmd,
		ownGroup: ownGroup,
		limits:   opts.Stop,
		exited:   make(chan struct{}),
		drained:  make(chan struct{}),
		done:     make(chan struct{}),
		stopped:  make(chan struct{}),
	}
	started.limits.SetDefaults()
	started.grace, started.endGrace = context.WithCancel(context.WithoutCancel(ctx))
	err := started.output.connect(cmd, opts.Stdout, opts.Stderr)
	if err == nil {
		err = cmd.Start()
	}
	started.output.closeWriters()
	if err != nil {
		started.endGrace()
		return nil, err
	}
	started.leader = identify(started.PID())
	go started.reap()
	go started.supervise()
	return started, nil
}

func (p *Process) PID() int {
	return p.cmd.Process.Pid
}

func (p *Process) Wait() error {
	<-p.done
	return p.err
}

func (p *Process) WaitExit() error {
	<-p.exited
	return p.exitErr
}

func (p *Process) Stop(ctx context.Context) {
	p.stopOnce.Do(func() { go p.stop() })
	ctx, cancel := context.WithTimeout(ctx, *p.limits.Timeout)
	defer cancel()
	select {
	case <-p.stopped:
	case <-ctx.Done():
		p.endGrace()
		<-p.stopped
	}
}

func (p *Process) reap() {
	p.exitErr = p.cmd.Wait()
	p.err = p.exitErr
	if p.ownGroup && !errors.Is(syscall.Kill(-p.PID(), 0), syscall.ESRCH) {
		p.survivors = withDescendants(nil, p.inOwnGroup)
	}
	close(p.exited)
	if err := p.output.wait(); p.err == nil {
		p.err = err
	}
	close(p.drained)
}

func (p *Process) supervise() {
	select {
	case <-p.ctx.Done():
	case <-p.drained:
	}
	if p.ctx.Err() != nil {
		p.Stop(context.WithoutCancel(p.ctx))
	}
	if p.err == nil {
		p.err = p.ctx.Err()
	}
	close(p.done)
}

func (p *Process) stop() {
	defer close(p.stopped)
	defer p.endGrace()
	interrupted := !p.ownGroup && isInterrupted(p.ctx)
	stopsShell := interrupted && p.leaderIsShell()
	if stopsShell {
		_ = p.cmd.Process.Signal(syscall.SIGSTOP)
	}
	members := p.findMembers(nil)
	if stopsShell {
		_ = p.cmd.Process.Signal(syscall.SIGTERM)
		_ = p.cmd.Process.Signal(syscall.SIGCONT)
	}
	if interrupted {
		members = withDescendants(members, orphanedInGroup())
		interruptGrace, cancel := context.WithTimeout(p.grace, *p.limits.Interrupt)
		defer cancel()
		if members = p.awaitExit(interruptGrace, members); len(members) == 0 {
			p.awaitOutput(p.grace)
		}
	}
	p.signal(members, syscall.SIGTERM)
	p.signal(members, syscall.SIGCONT)
	members = p.awaitExit(p.grace, members)

	killGrace, cancel := context.WithTimeout(context.Background(), killGracePeriod)
	defer cancel()
	p.signal(members, syscall.SIGKILL)
	p.awaitExit(killGrace, members)
	p.awaitOutput(killGrace)
	p.output.abandon()
	<-p.drained
}

func (p *Process) awaitExit(ctx context.Context, members []member) []member {
	for interval := minPollInterval; len(members) > 0; interval = min(2*interval, maxPollInterval) {
		select {
		case <-ctx.Done():
			return members
		case <-time.After(interval):
			members = p.findMembers(members)
		}
	}
	return nil
}

func (p *Process) awaitOutput(ctx context.Context) {
	select {
	case <-ctx.Done():
	case <-p.drained:
	}
}

func (p *Process) findMembers(known []member) []member {
	ownsGroup := false
	select {
	case <-p.exited:
		known = slices.Concat(known, p.survivors)
	default:
		known = slices.Concat([]member{p.leader}, known)
		ownsGroup = p.ownGroup
	}
	var members []member
	for _, m := range known {
		if !slices.Contains(members, m) && m.running() {
			members = append(members, m)
			ownsGroup = ownsGroup || p.inOwnGroup(m.pid)
		}
	}
	if len(members) == 0 && !ownsGroup {
		return nil
	}
	return withDescendants(members, func(pid int) bool { return ownsGroup && p.inOwnGroup(pid) })
}

func (p *Process) signal(members []member, signal syscall.Signal) {
	if slices.ContainsFunc(members, func(m member) bool { return p.inOwnGroup(m.pid) }) {
		_ = syscall.Kill(-p.PID(), signal)
	}
	for _, m := range members {
		if !p.inOwnGroup(m.pid) {
			_ = syscall.Kill(m.pid, signal)
		}
	}
}

func (p *Process) inOwnGroup(pid int) bool {
	return p.ownGroup && inGroup(pid, p.PID())
}

func (p *Process) leaderIsShell() bool {
	arguments, err := (&process.Process{Pid: int32(p.PID())}).CmdlineSlice()
	commandArguments := p.cmd.Args[len(p.cmd.Args)-2:]
	return err == nil && len(arguments) > 2 && slices.Equal(arguments[len(arguments)-2:], commandArguments)
}

func isInterrupted(ctx context.Context) bool {
	cause := context.Cause(ctx)
	return cause != nil && strings.HasPrefix(cause.Error(), os.Interrupt.String())
}

func hasTerminal() bool {
	terminal, err := os.OpenFile("/dev/tty", os.O_RDWR, 0)
	if err != nil {
		return false
	}
	_ = terminal.Close()
	return true
}
