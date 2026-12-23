package runtime

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"os"
	"os/signal"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/pkg/errors"
	"github.com/vcwx/rpm/config"
	rpmexec "github.com/vcwx/rpm/exec"
	"github.com/vcwx/rpm/files"
	"github.com/vcwx/rpm/reload"
)

type ProcessRunner interface {
	Start(ctx context.Context, target TargetProcess, sink EventSink) (Process, error)
}

type ReadinessRunner interface {
	Run(ctx context.Context, target TargetProcess, sink EventSink) error
}

type Process interface {
	Wait() error
	Stop(ctx context.Context) error
}

type DependencyRunner interface {
	Up(ctx context.Context, blueprint string, plan *Plan) (DependencyStartup, error)
	Down(ctx context.Context, blueprint string, plan *Plan) error
}

type DependencyStartup struct {
	Env map[string]string
}

type DependencyError struct {
	Ref string
	Err error
}

func NewDependencyError(ref string, err error) error {
	if err == nil {
		return nil
	}
	return DependencyError{Ref: ref, Err: err}
}

func (e DependencyError) Error() string {
	return e.Err.Error()
}

func (e DependencyError) Unwrap() error {
	return e.Err
}

type ReloadWatcher interface {
	Watch(ctx context.Context, watches []Watch, debounce time.Duration, onChange func(reload.Change)) error
}

type EventSink interface {
	Emit(Event)
}

type ControlAction struct {
	Type string
	Ref  string
}

type Event struct {
	Type    string `json:"type"`
	Source  string `json:"source,omitempty"`
	Ref     string `json:"ref,omitempty"`
	Bundle  string `json:"bundle,omitempty"`
	Name    string `json:"name,omitempty"`
	Kind    string `json:"kind,omitempty"`
	Status  string `json:"status,omitempty"`
	Path    string `json:"path,omitempty"`
	Line    string `json:"line,omitempty"`
	Error   string `json:"error,omitempty"`
	Stream  string `json:"stream,omitempty"`
	Message string `json:"message,omitempty"`
}

const (
	EventUnitDeclared       = "unit_declared"
	EventProcessStarted     = "process_started"
	EventProcessOutput      = "process_output"
	EventProcessExited      = "process_exited"
	EventDependencyStarted  = "dependency_started"
	EventDependencyFailed   = "dependency_failed"
	EventReloadStarted      = "reload_started"
	EventReloadCompleted    = "reload_completed"
	EventEnvironmentStopped = "environment_stopped"

	ActionRestartTarget = "restart_target"
	ActionRestartAll    = "restart_all"
)

type Options struct {
	ProcessRunner    ProcessRunner
	ReadinessRunner  ReadinessRunner
	DependencyRunner DependencyRunner
	ReloadWatcher    ReloadWatcher
	EventSink        EventSink
	Stop             config.StopConfig
	ControlActions   <-chan ControlAction
	NoDeps           bool
	NoReload         bool
	Interactive      bool
}

type Runner struct {
	processes map[string]Process
	plan      *Plan
	done      chan processExit
	mu        sync.Mutex
	opts      Options
	cancel    context.CancelFunc
	wg        sync.WaitGroup
	closing   chan struct{}
	closeOnce sync.Once
	stopping  bool
	servers   *reload.Servers
}

var errNotRunning = errors.New("runtime is not running")

func NewRunner(opts Options) *Runner {
	if opts.EventSink == nil {
		opts.EventSink = discardSink{}
	}
	opts.Stop.SetDefaults()
	r := &Runner{
		opts:      opts,
		processes: make(map[string]Process),
		done:      make(chan processExit),
		closing:   make(chan struct{}),
		servers:   reload.NewServers(*opts.Stop.Reload),
	}
	return r
}

func (r *Runner) setCancel(cancel context.CancelFunc) {
	r.mu.Lock()
	r.cancel = cancel
	stopping := r.stopping
	r.mu.Unlock()
	if stopping {
		cancel()
	}
}

func (r *Runner) setPlan(plan *Plan) {
	r.mu.Lock()
	r.plan = plan
	r.mu.Unlock()
}

func (r *Runner) getPlan() *Plan {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.plan
}

func (r *Runner) shutdown(ctx context.Context) {
	r.mu.Lock()
	r.stopping = true
	processes := make(map[string]Process, len(r.processes))
	for ref, process := range r.processes {
		processes[ref] = process
	}
	r.mu.Unlock()
	r.closeOnce.Do(func() { close(r.closing) })
	for _, ref := range slices.Sorted(maps.Keys(processes)) {
		if process := processes[ref]; process != nil {
			_ = process.Stop(ctx)
		}
	}
	r.wg.Wait()
}

func (r *Runner) emitExit(exit processExit) {
	select {
	case r.done <- exit:
	case <-r.closing:
	}
}

type startupContext struct {
	plan        *Plan
	startedDeps bool
	watchCancel context.CancelFunc
	recordedErr error
}

type startupStep func(context.Context, *startupContext) error

func (r *Runner) startupSteps() []startupStep {
	return []startupStep{
		r.startDependencies,
		r.runBlockingTargets,
		r.startTargets,
		r.startReloadWatcher,
	}
}

func (r *Runner) startDependencies(ctx context.Context, state *startupContext) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if r.opts.DependencyRunner == nil || r.opts.NoDeps || len(state.plan.Dependencies) == 0 {
		return nil
	}
	startup, err := r.opts.DependencyRunner.Up(ctx, state.plan.Environment.Name, state.plan)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		r.emitDependencyFailure(state.plan, err)
		return err
	}
	state.plan = planWithDependencyEnv(state.plan, startup.Env)
	state.startedDeps = true
	r.setPlan(state.plan)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	for _, dep := range state.plan.Dependencies {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		r.opts.EventSink.Emit(Event{Type: EventDependencyStarted, Ref: dep.Ref})
	}
	return nil
}

func (r *Runner) runBlockingTargets(ctx context.Context, state *startupContext) error {
	for _, target := range slices.Concat(state.plan.BeforeTargets, state.plan.DepTargets) {
		if err := r.runBlockingTarget(ctx, target); err != nil {
			return err
		}
	}
	return nil
}

func (r *Runner) startTargets(ctx context.Context, state *startupContext) error {
	for _, ref := range targetOrder(state.plan) {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		target, ok := targetByRef(state.plan, ref)
		if !ok {
			continue
		}
		if err := r.startTarget(ctx, target); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if r.opts.Interactive {
				state.recordedErr = firstErr(state.recordedErr, err)
				continue
			}
			return err
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err := r.runReadiness(ctx, target); err != nil {
			return err
		}
	}
	return nil
}

func (r *Runner) startReloadWatcher(ctx context.Context, state *startupContext) error {
	if !r.reloadEnabled(state.plan) || r.opts.ReloadWatcher == nil {
		return nil
	}
	watches := enabledWatches(state.plan)
	if len(watches) == 0 {
		return nil
	}
	debounce, err := time.ParseDuration(state.plan.Environment.LiveReload.Debounce)
	if err != nil {
		return fmt.Errorf("invalid live_reload.debounce: %w", err)
	}
	watchCtx, cancel := context.WithCancel(ctx)
	state.watchCancel = cancel
	plan := state.plan
	r.wg.Add(1)
	go func() {
		defer r.wg.Done()
		if err = r.opts.ReloadWatcher.Watch(watchCtx, watches, debounce, func(change reload.Change) {
			_ = r.reloadTarget(ctx, plan, change)
		}); err != nil && ctx.Err() == nil {
			r.emitExit(processExit{err: err})
		}
	}()
	return nil
}

func (r *Runner) Up(ctx context.Context, plan *Plan) error {
	closedOutput := make(chan os.Signal, 1)
	signal.Notify(closedOutput, syscall.SIGPIPE)
	defer signal.Stop(closedOutput)
	ctx, cancel := context.WithCancel(ctx)
	r.setCancel(cancel)
	defer cancel()
	defer func() { r.shutdown(context.WithoutCancel(ctx)) }()
	r.declareUnits(plan)
	r.setPlan(plan)

	state := &startupContext{plan: plan, watchCancel: func() {}}
	defer func() {
		r.tearDown(ctx, state.plan, state.startedDeps)
		state.watchCancel()
	}()
	for _, step := range r.startupSteps() {
		if ctx.Err() != nil {
			return state.recordedErr
		}
		err := step(ctx, state)
		if ctx.Err() != nil {
			return state.recordedErr
		}
		if err != nil {
			if r.opts.Interactive {
				return r.waitForQuitAfterError(ctx, state.plan, err)
			}
			return err
		}
	}

	for {
		if r.idle() && state.recordedErr == nil {
			return nil
		}
		select {
		case <-ctx.Done():
			return state.recordedErr
		case action, ok := <-r.opts.ControlActions:
			if !ok {
				continue
			}
			r.handleControlAction(ctx, state.plan, action)
		case exit := <-r.done:
			if exit.ref != "" {
				if !r.removeProcess(exit.ref, exit.process) {
					continue
				}
				event := Event{Type: EventProcessExited, Ref: exit.ref}
				if exit.err != nil {
					event.Error = exit.err.Error()
				}
				r.opts.EventSink.Emit(event)
			}
			if exit.err != nil {
				if r.opts.Interactive {
					state.recordedErr = firstErr(state.recordedErr, exit.err)
					continue
				}
				return exit.err
			}
		}
	}
}

func (r *Runner) Restart(ctx context.Context, ref string) error {
	plan := r.getPlan()
	if plan == nil {
		return errNotRunning
	}
	return r.restartTarget(ctx, plan, ref, "")
}

func (r *Runner) RestartAll(ctx context.Context) error {
	plan := r.getPlan()
	if plan == nil {
		return errNotRunning
	}
	for _, ref := range targetOrder(plan) {
		if _, ok := targetByRef(plan, ref); ok {
			if err := r.Restart(ctx, ref); err != nil {
				return err
			}
		}
	}
	return nil
}

func (r *Runner) Stop() {
	r.mu.Lock()
	r.stopping = true
	if r.cancel != nil {
		r.cancel()
	}
	r.mu.Unlock()
}

func (r *Runner) tearDown(ctx context.Context, plan *Plan, startedDeps bool) {
	ctx = context.WithoutCancel(ctx)
	r.servers.Close()
	r.stopProcesses(ctx)
	r.stopDependencies(ctx, plan, startedDeps)
	r.opts.EventSink.Emit(Event{Type: EventEnvironmentStopped, Ref: plan.Environment.Name})
}

func (r *Runner) handleControlAction(ctx context.Context, plan *Plan, action ControlAction) {
	switch action.Type {
	case ActionRestartTarget:
		if action.Ref != "" {
			_ = r.restartTarget(ctx, plan, action.Ref, "tui")
		}
	case ActionRestartAll:
		for _, ref := range targetOrder(plan) {
			_ = r.restartTarget(ctx, plan, ref, "tui")
		}
	}
}

type processExit struct {
	ref     string
	process Process
	err     error
}

func (r *Runner) idle() bool {
	return r.servers.Idle(func() bool { return len(r.processSnapshot()) == 0 })
}

func (r *Runner) isStopping() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.stopping
}

func (r *Runner) removeProcess(ref string, process Process) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.processes[ref] == process {
		delete(r.processes, ref)
		return true
	}
	return false
}

func (r *Runner) takeProcess(ref string) Process {
	r.mu.Lock()
	defer r.mu.Unlock()
	process := r.processes[ref]
	delete(r.processes, ref)
	return process
}

func (r *Runner) processSnapshot() map[string]Process {
	r.mu.Lock()
	defer r.mu.Unlock()
	processes := make(map[string]Process, len(r.processes))
	for ref, process := range r.processes {
		processes[ref] = process
	}
	return processes
}

func (r *Runner) stopProcesses(ctx context.Context) {
	processes := r.processSnapshot()
	for _, ref := range slices.Sorted(maps.Keys(processes)) {
		if process := processes[ref]; process != nil {
			_ = process.Stop(ctx)
			r.removeProcess(ref, process)
		}
	}
}

func (r *Runner) stopProcess(ctx context.Context, ref string) {
	if process := r.processSnapshot()[ref]; process != nil {
		_ = process.Stop(ctx)
		r.removeProcess(ref, process)
	}
}

func (r *Runner) Down(ctx context.Context, plan *Plan) error {
	if r.opts.DependencyRunner != nil {
		if err := r.opts.DependencyRunner.Down(ctx, plan.Environment.Name, plan); err != nil {
			return err
		}
	}
	r.opts.EventSink.Emit(Event{Type: EventEnvironmentStopped, Ref: plan.Environment.Name})
	return nil
}

func (r *Runner) startTarget(ctx context.Context, target TargetProcess) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if r.isStopping() {
		return errNotRunning
	}
	if r.opts.ProcessRunner == nil {
		return fmt.Errorf("process runner is required")
	}
	process, err := r.opts.ProcessRunner.Start(ctx, target, r.opts.EventSink)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		r.opts.EventSink.Emit(Event{Type: EventProcessExited, Ref: target.Ref, Error: err.Error()})
		return err
	}
	r.mu.Lock()
	if r.stopping || ctx.Err() != nil {
		r.mu.Unlock()
		_ = process.Stop(context.WithoutCancel(ctx))
		return firstErr(ctx.Err(), errNotRunning)
	}
	r.processes[target.Ref] = process
	r.wg.Add(1)
	r.mu.Unlock()
	go func() {
		defer r.wg.Done()
		r.emitExit(processExit{ref: target.Ref, process: process, err: process.Wait()})
	}()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	r.opts.EventSink.Emit(Event{Type: EventProcessStarted, Ref: target.Ref})
	return nil
}

func (r *Runner) runReadiness(ctx context.Context, target TargetProcess) error {
	if strings.TrimSpace(target.ReadinessCmd) == "" {
		return nil
	}
	err := fmt.Errorf("readiness runner is required")
	if r.opts.ReadinessRunner != nil {
		err = r.opts.ReadinessRunner.Run(ctx, target, r.opts.EventSink)
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err == nil {
		return nil
	}
	err = errors.Wrapf(err, "%s readiness check failed", target.Ref)
	r.stopProcess(context.WithoutCancel(ctx), target.Ref)
	r.opts.EventSink.Emit(Event{Type: EventProcessExited, Ref: target.Ref, Error: err.Error()})
	return err
}

func (r *Runner) runBlockingTarget(ctx context.Context, target TargetProcess) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if r.opts.ProcessRunner == nil {
		return fmt.Errorf("process runner is required")
	}
	start := r.opts.ProcessRunner.Start
	if runner, ok := r.opts.ProcessRunner.(foregroundRunner); ok && !r.opts.Interactive {
		start = runner.StartForeground
	}
	process, err := start(ctx, target, r.opts.EventSink)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		r.opts.EventSink.Emit(Event{Type: EventProcessExited, Ref: target.Ref, Error: err.Error()})
		return err
	}
	if ctx.Err() != nil {
		_ = process.Stop(context.WithoutCancel(ctx))
		return ctx.Err()
	}
	r.opts.EventSink.Emit(Event{Type: EventProcessStarted, Ref: target.Ref})
	wait := make(chan error, 1)
	go func() {
		wait <- process.Wait()
	}()
	select {
	case err = <-wait:
	case <-ctx.Done():
		_ = process.Stop(context.WithoutCancel(ctx))
		<-wait
		return ctx.Err()
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	event := Event{Type: EventProcessExited, Ref: target.Ref}
	if err != nil {
		event.Error = err.Error()
	}
	r.opts.EventSink.Emit(event)
	return err
}

func (r *Runner) restartTarget(ctx context.Context, plan *Plan, ref string, path string) error {
	server, err := r.server(ctx, plan, ref, path)
	if err != nil {
		return err
	}
	return r.servers.Restart(ctx, server)
}

func (r *Runner) reloadTarget(ctx context.Context, plan *Plan, change reload.Change) error {
	server, err := r.server(ctx, plan, change.Ref, change.Path)
	if err != nil {
		return err
	}
	return r.servers.Reload(ctx, server, change.Received)
}

func (r *Runner) server(ctx context.Context, plan *Plan, ref string, path string) (reload.Server, error) {
	target, ok := targetByRef(plan, ref)
	if !ok {
		return reload.Server{}, fmt.Errorf("unknown target %q", ref)
	}
	if r.isStopping() {
		return reload.Server{}, errNotRunning
	}
	return reload.Server{
		Ref: ref,
		Stop: func(stopCtx context.Context) {
			r.opts.EventSink.Emit(Event{Type: EventReloadStarted, Ref: ref, Path: path})
			if process := r.takeProcess(ref); process != nil {
				_ = process.Stop(stopCtx)
			}
		},
		Start: func() error {
			completed := Event{Type: EventReloadCompleted, Ref: ref, Path: path}
			err := r.startTarget(ctx, targetWithCurrentDotenv(target, plan.DependencyEnv))
			if err != nil {
				completed.Error = err.Error()
			}
			r.opts.EventSink.Emit(completed)
			return err
		},
	}, nil
}

func (r *Runner) reloadEnabled(plan *Plan) bool {
	return !r.opts.NoReload && plan.Environment.LiveReload.Enabled
}

type foregroundRunner interface {
	StartForeground(ctx context.Context, target TargetProcess, sink EventSink) (Process, error)
}

type startShell func(ctx context.Context, command string, opts *rpmexec.ShellOptions) (*rpmexec.Process, error)

type ShellProcessRunner struct {
	shell string
	stop  config.StopConfig
	out   io.Writer
	err   io.Writer
}

func NewShellProcessRunner(shell string, out io.Writer, err io.Writer) *ShellProcessRunner {
	return &ShellProcessRunner{shell: shell, out: out, err: err}
}

func (r *ShellProcessRunner) WithStop(stop config.StopConfig) *ShellProcessRunner {
	r.stop = stop
	return r
}

func (r *ShellProcessRunner) Start(ctx context.Context, target TargetProcess, sink EventSink) (Process, error) {
	return r.start(ctx, target, sink, rpmexec.StartProcess)
}

func (r *ShellProcessRunner) StartForeground(ctx context.Context, target TargetProcess, sink EventSink) (Process, error) {
	return r.start(ctx, target, sink, rpmexec.StartForegroundProcess)
}

func (r *ShellProcessRunner) start(ctx context.Context, target TargetProcess, sink EventSink, start startShell) (Process, error) {
	stdout := NewEventWriter(sink, target.Ref, "stdout")
	stderr := NewEventWriter(sink, target.Ref, "stderr")
	process, err := start(ctx, target.Command, &rpmexec.ShellOptions{
		WorkDir: target.WorkingDir,
		Env:     rpmexec.ProcessEnv(target.Env),
		Shell:   r.shell,
		Stop:    r.stop,
		Stdout:  stdout,
		Stderr:  stderr,
	})
	if err != nil {
		return nil, err
	}
	return &shellProcess{process: process, stdout: stdout, stderr: stderr}, nil
}

func (r *ShellProcessRunner) Run(ctx context.Context, target TargetProcess, sink EventSink) error {
	target.Command = target.ReadinessCmd
	process, err := r.Start(ctx, target, sink)
	if err != nil {
		return err
	}
	return process.Wait()
}

type shellProcess struct {
	process *rpmexec.Process
	stdout  io.Closer
	stderr  io.Closer
}

func (p *shellProcess) PID() int {
	return p.process.PID()
}

func (p *shellProcess) Wait() error {
	err := p.process.Wait()
	_ = p.stdout.Close()
	_ = p.stderr.Close()
	return err
}

func (p *shellProcess) Stop(ctx context.Context) error {
	p.process.Stop(ctx)
	_ = p.Wait()
	return nil
}

type LineEventSink struct {
	mu  sync.Mutex
	out io.Writer
	err io.Writer
}

func NewLineEventSink(out io.Writer, err io.Writer) *LineEventSink {
	return &LineEventSink{out: out, err: err}
}

func (s *LineEventSink) Emit(event Event) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	w := s.out
	if (event.Error != "" || event.Stream == "stderr") && s.err != nil {
		w = s.err
	}
	if w == nil {
		return
	}
	data, err := json.Marshal(event)
	if err != nil {
		_, _ = fmt.Fprintln(w, `{"type":"event_error","error":`+strconvQuote(err.Error())+`}`)
		return
	}
	_, _ = fmt.Fprintln(w, string(data))
}

type SourceEventSink struct {
	environment string
	sinks       []EventSink
	mu          sync.Mutex
}

func NewSourceEventSink(environment string, sinks ...EventSink) *SourceEventSink {
	return &SourceEventSink{environment: environment, sinks: sinks}
}

func (s *SourceEventSink) Emit(event Event) {
	event.Source = event.Ref
	if event.Source == "" && strings.HasPrefix(event.Type, "environment_") {
		event.Source = s.environment
	}
	if event.Source == "" {
		event.Source = "rpm"
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, sink := range s.sinks {
		if sink != nil {
			sink.Emit(event)
		}
	}
}

type lineEventWriter struct {
	sink    EventSink
	ref     string
	stream  string
	mu      sync.Mutex
	pending []byte
}

func NewEventWriter(sink EventSink, ref string, stream string) io.WriteCloser {
	if sink == nil {
		sink = discardSink{}
	}
	return &lineEventWriter{sink: sink, ref: ref, stream: stream}
}

func (w *lineEventWriter) Write(data []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.pending = append(w.pending, data...)
	w.emitLines(false)
	return len(data), nil
}

func (w *lineEventWriter) Close() error {
	w.flush()
	return nil
}

func (w *lineEventWriter) flush() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.emitLines(true)
}

func (w *lineEventWriter) emitLines(atEOF bool) {
	for len(w.pending) > 0 {
		advance, line, _ := bufio.ScanLines(w.pending, atEOF)
		if advance == 0 {
			return
		}
		w.sink.Emit(Event{Type: EventProcessOutput, Ref: w.ref, Stream: w.stream, Line: string(line)})
		w.pending = w.pending[advance:]
	}
}

type discardSink struct{}

func (discardSink) Emit(Event) {}

func targetOrder(plan *Plan) []string {
	if len(plan.RunOrder) == 0 {
		refs := make([]string, 0, len(plan.Targets))
		for _, target := range plan.Targets {
			refs = append(refs, target.Ref)
		}
		sort.Strings(refs)
		return refs
	}
	refs := make([]string, 0, len(plan.RunOrder))
	for _, ref := range plan.RunOrder {
		if _, ok := targetByRef(plan, ref); ok {
			refs = append(refs, ref)
		}
	}
	return refs
}

func targetByRef(plan *Plan, ref string) (TargetProcess, bool) {
	for _, target := range plan.Targets {
		if target.Ref == ref {
			return target, true
		}
	}
	return TargetProcess{}, false
}

func (r *Runner) declareUnits(plan *Plan) {
	for _, dep := range plan.Dependencies {
		r.declareUnit(dep.Ref, "dependency")
	}
	for _, target := range plan.BeforeTargets {
		r.declareUnit(target.Ref, "before")
	}
	for _, target := range plan.DepTargets {
		r.declareUnit(target.Ref, "dep_target")
	}
	for _, target := range plan.Targets {
		r.declareUnit(target.Ref, "target")
	}
}

func (r *Runner) declareUnit(ref string, kind string) {
	bundle, name := splitRef(ref)
	r.opts.EventSink.Emit(Event{
		Type:   EventUnitDeclared,
		Ref:    ref,
		Bundle: bundle,
		Name:   name,
		Kind:   kind,
		Status: "pending",
	})
}

func (r *Runner) emitDependencyFailure(plan *Plan, err error) {
	var depErr DependencyError
	if errors.As(err, &depErr) && depErr.Ref != "" {
		r.opts.EventSink.Emit(Event{Type: EventDependencyFailed, Ref: depErr.Ref, Error: err.Error()})
		return
	}
	r.opts.EventSink.Emit(Event{Type: EventDependencyFailed, Ref: "dependencies", Error: err.Error()})
}

func (r *Runner) waitForQuitAfterError(ctx context.Context, plan *Plan, err error) error {
	for {
		select {
		case <-ctx.Done():
			return err
		case action, ok := <-r.opts.ControlActions:
			if !ok {
				continue
			}
			r.handleControlAction(ctx, plan, action)
		case exit := <-r.done:
			if exit.ref == "" {
				continue
			}
			if !r.removeProcess(exit.ref, exit.process) {
				continue
			}
			event := Event{Type: EventProcessExited, Ref: exit.ref}
			if exit.err != nil {
				event.Error = exit.err.Error()
			}
			r.opts.EventSink.Emit(event)
		}
	}
}

func (r *Runner) stopDependencies(ctx context.Context, plan *Plan, started bool) {
	if started && r.opts.DependencyRunner != nil {
		_ = r.opts.DependencyRunner.Down(ctx, plan.Environment.Name, plan)
	}
}

func splitRef(ref string) (string, string) {
	bundle, name, ok := strings.Cut(ref, ":")
	if !ok {
		return "", ref
	}
	return bundle, name
}

func firstErr(existing error, next error) error {
	if existing != nil {
		return existing
	}
	return next
}

func enabledWatches(plan *Plan) []Watch {
	watches := []Watch{}
	for _, watch := range plan.Watches {
		if watch.Enabled && watch.Reload {
			watches = append(watches, watch)
		}
	}
	return watches
}

func planWithDependencyEnv(plan *Plan, env map[string]string) *Plan {
	if len(env) == 0 {
		return plan
	}
	syncDependencyEnvDotenvFiles(plan, env)
	next := plan.MapTargets(func(target TargetProcess) TargetProcess {
		return targetWithDependencyEnv(target, env)
	})
	next.DependencyEnv = env
	return next
}

const (
	dotenvBlockBegin = rpmexec.DependencyEnvBegin
	dotenvBlockEnd   = rpmexec.DependencyEnvEnd
)

// syncDependencyEnvDotenvFiles defines dependency env vars (such as published
// ports) inside every target dotenv file. Processes get resolved values
// injected into their environment, but applications that reload dotenv files
// themselves expand ${VAR} from the file's own scope, so the definitions must
// exist in the file for those values to resolve.
func syncDependencyEnvDotenvFiles(plan *Plan, env map[string]string) {
	seen := make(map[string]bool)
	for _, target := range plan.AllTargets() {
		for _, file := range target.DotenvFiles {
			if seen[file] {
				continue
			}
			seen[file] = true
			upsertDependencyEnvBlock(file, env)
		}
	}
}

// upsertDependencyEnvBlock prepends a managed block defining all dependency
// env vars, replacing any block from a previous run. The block sits at the top
// of the file because dotenv loaders expand ${VAR} from definitions made
// earlier in the same file. Best effort: missing, unreadable or unwritable
// files are left alone.
func upsertDependencyEnvBlock(path string, env map[string]string) {
	data, err := os.ReadFile(path)
	if err != nil {
		return
	}
	content := string(data)
	body, hadBlock := stripDependencyEnvBlock(content)
	if len(env) == 0 {
		if hadBlock {
			_ = files.WriteAtomic(path, []byte(body), dotenvFileMode(path))
		}
		return
	}
	var block strings.Builder
	block.WriteString(dotenvBlockBegin + "\n")
	for _, key := range slices.Sorted(maps.Keys(env)) {
		block.WriteString(key + "=" + env[key] + "\n")
	}
	block.WriteString(dotenvBlockEnd + "\n")
	next := block.String() + body
	if next == content {
		return
	}
	_ = files.WriteAtomic(path, []byte(next), dotenvFileMode(path))
}

func stripDependencyEnvBlock(content string) (string, bool) {
	lines := strings.Split(content, "\n")
	kept := make([]string, 0, len(lines))
	stripped := false
	inBlock := false
	for _, line := range lines {
		if line == dotenvBlockBegin {
			inBlock = true
			stripped = true
			continue
		}
		if inBlock {
			if line == dotenvBlockEnd {
				inBlock = false
			}
			continue
		}
		kept = append(kept, line)
	}
	return strings.Join(kept, "\n"), stripped
}

func dotenvFileMode(path string) os.FileMode {
	if info, err := os.Stat(path); err == nil {
		return info.Mode().Perm()
	}
	return 0o644
}

func targetWithDependencyEnv(target TargetProcess, env map[string]string) TargetProcess {
	values := copyStringMap(target.Env)
	if values == nil {
		values = make(map[string]string)
	}
	dotenv := targetDotenvEnv(target)
	for key, value := range dotenv {
		dotenv[key] = substituteEnv(value, env)
		values[key] = dotenv[key]
	}
	for key, value := range env {
		values[key] = value
	}
	target.Env = values
	target.DotenvEnv = dotenv
	return target
}

func targetWithCurrentDotenv(target TargetProcess, dependencyEnv map[string]string) TargetProcess {
	if target.BaseEnv != nil {
		target.Env = target.BaseEnv
	}
	return targetWithDependencyEnv(target, dependencyEnv)
}

func targetDotenvEnv(target TargetProcess) map[string]string {
	values := make(map[string]string)
	for _, file := range target.DotenvFiles {
		fileVars, err := rpmexec.LoadDotenv(file)
		if err != nil {
			continue
		}
		for key, value := range fileVars {
			values[key] = value
		}
	}
	if len(values) > 0 || len(target.DotenvFiles) > 0 {
		return values
	}
	return copyStringMap(target.DotenvEnv)
}

var envReference = regexp.MustCompile(`\$\{[^}]*\}`)

func substituteEnv(value string, env map[string]string) string {
	return envReference.ReplaceAllStringFunc(value, func(reference string) string {
		if replacement, ok := env[reference[2:len(reference)-1]]; ok {
			return replacement
		}
		return reference
	})
}

func copyStringMap(values map[string]string) map[string]string {
	if len(values) == 0 {
		return nil
	}
	copied := make(map[string]string, len(values))
	for key, value := range values {
		copied[key] = value
	}
	return copied
}

func strconvQuote(value string) string {
	data, _ := json.Marshal(value)
	return string(data)
}
