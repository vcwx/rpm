package integration

import (
	"bytes"
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	envruntime "github.com/vcwx/rpm/environments/runtime"
	rpmexec "github.com/vcwx/rpm/exec"
)

const (
	backgroundChildCommand = `sleep 60 & echo $! > child.pid; wait; echo done`
	gracefulChildCommand   = `sh -c 'trap "echo graceful > stopped; exit 0" TERM; echo $$ > child.pid; while :; do sleep 0.05; done'; echo done`
	stubbornChildCommand   = `trap "" TERM; sh -c 'echo $$ > child.pid; while :; do sleep 0.05; done'; echo done`
	slowCleanupServer      = `trap "" PIPE; trap "sleep 0.3 && echo graceful > stopped; exit 0" TERM; echo $$ > child.pid; while :; do sleep 0.05; done`
)

func TestIntegration_CancelledCommandStopsChildProcesses(t *testing.T) {
	if os.Getenv("RPM_TEST_WITHOUT_TERMINAL") == "" {
		cmd := exec.Command(os.Args[0], "-test.run=^"+t.Name()+"$", "-test.count=1")
		cmd.Env = append(os.Environ(), "RPM_TEST_WITHOUT_TERMINAL=1")
		cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
		output, err := cmd.CombinedOutput()
		require.NoError(t, err, string(output))
		return
	}
	dir := t.TempDir()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	result := make(chan error, 1)
	go func() {
		result <- rpmexec.RunCommand(ctx, backgroundChildCommand, &rpmexec.ShellOptions{
			WorkDir: dir,
			Env:     os.Environ(),
			Shell:   "/bin/sh",
			Stdout:  &bytes.Buffer{},
			Stderr:  &bytes.Buffer{},
		})
	}()
	child := childPID(t, dir)

	cancel()

	select {
	case err := <-result:
		require.ErrorIs(t, err, context.Canceled)
	case <-time.After(5 * time.Second):
		t.Fatal("command did not return after cancellation")
	}
	assertProcessExits(t, child)
}

func TestIntegration_CancelledCommandThatExitsCleanlyIsNotSuccessful(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	dir := t.TempDir()
	process, err := rpmexec.StartProcess(ctx, `trap "exit 0" TERM; echo $$ > child.pid; while :; do sleep 0.05; done`, &rpmexec.ShellOptions{WorkDir: dir})
	require.NoError(t, err)
	childPID(t, dir)

	cancel()

	require.ErrorIs(t, process.Wait(), context.Canceled)
}

func TestIntegration_EnvironmentProcessStopsGracefully(t *testing.T) {
	t.Parallel()
	for _, cancelled := range []bool{false, true} {
		dir := t.TempDir()
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		process := startEnvironmentProcess(t, ctx, dir, gracefulChildCommand)
		child := childPID(t, dir)

		if cancelled {
			cancel()
		}
		require.NoError(t, process.Stop(context.Background()))

		assertProcessExits(t, child)
		stopped, err := os.ReadFile(filepath.Join(dir, "stopped"))
		require.NoError(t, err)
		assert.Equal(t, "graceful\n", string(stopped))
	}
}

func TestIntegration_EnvironmentProcessKillsChildrenThatIgnoreTermination(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	process := startEnvironmentProcess(t, context.Background(), dir, stubbornChildCommand)
	child := childPID(t, dir)
	stopCtx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()

	require.NoError(t, process.Stop(stopCtx))

	require.Error(t, process.Wait())
	assertProcessExits(t, child)
}

func TestIntegration_ChildrenFinishCleanupAfterTheShellExits(t *testing.T) {
	shouldSkip(t)
	t.Parallel()
	for _, command := range []string{
		"sh server.sh 2>&1 | cat",
		"sh server.sh; echo stopped",
		"sh server.sh >/dev/null 2>&1; echo stopped",
	} {
		t.Run(command, func(t *testing.T) {
			t.Parallel()
			dir := slowCleanupDir(t)
			process := startEnvironmentProcess(t, context.Background(), dir, command)
			childPID(t, dir)

			require.NoError(t, process.Stop(context.Background()))

			assert.Equal(t, "graceful\n", readFile(t, filepath.Join(dir, "stopped")))
		})
	}
}

func TestIntegration_CancelledCommandReturnsAfterItsChildrenStopped(t *testing.T) {
	shouldSkip(t)
	t.Parallel()
	dir := slowCleanupDir(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	result := make(chan error, 1)
	go func() {
		result <- rpmexec.RunCommand(ctx, "sh server.sh >/dev/null 2>&1; echo stopped", &rpmexec.ShellOptions{WorkDir: dir})
	}()
	childPID(t, dir)

	cancel()

	require.ErrorIs(t, <-result, context.Canceled)
	assert.Equal(t, "graceful\n", readFile(t, filepath.Join(dir, "stopped")))
}

func TestIntegration_StopCleansUpAfterACrashedServer(t *testing.T) {
	shouldSkip(t)
	t.Parallel()
	dir := t.TempDir()
	process, err := rpmexec.StartProcess(context.Background(), "sleep 60 >/dev/null 2>&1 & echo $! > child.pid; exit 3", &rpmexec.ShellOptions{WorkDir: dir})
	require.NoError(t, err)
	worker := childPID(t, dir)
	require.Error(t, process.Wait())

	process.Stop(context.Background())

	assertProcessExits(t, worker)
}

func TestIntegration_BackgroundChildrenOutliveACompletedCommand(t *testing.T) {
	shouldSkip(t)
	t.Parallel()
	dir := t.TempDir()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	require.NoError(t, rpmexec.RunCommand(ctx, "sleep 60 >/dev/null 2>&1 & echo $! > child.pid", &rpmexec.ShellOptions{WorkDir: dir}))
	daemon := childPID(t, dir)
	cancel()

	assert.Never(t, func() bool {
		return syscall.Kill(daemon, 0) != nil
	}, 200*time.Millisecond, 20*time.Millisecond)
}

func TestIntegration_ChildInAnotherGroupDoesNotBlockStop(t *testing.T) {
	shouldSkip(t)
	t.Parallel()
	if _, err := exec.LookPath("timeout"); err != nil {
		t.Skip("timeout is not installed")
	}
	dir := t.TempDir()
	process := startEnvironmentProcess(t, context.Background(), dir, `timeout 60 sh -c 'echo $$ > child.pid; while :; do sleep 0.05; done'; echo done`)
	child := childPID(t, dir)
	stopped := make(chan error, 1)

	go func() { stopped <- process.Stop(context.Background()) }()

	select {
	case err := <-stopped:
		require.NoError(t, err)
	case <-time.After(5 * time.Second):
		t.Fatal("process did not stop")
	}
	assertProcessExits(t, child)
}

func TestIntegration_SignalStopsEnvironment(t *testing.T) {
	t.Parallel()
	binary := hostBinary(t)

	for _, signal := range []syscall.Signal{syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP} {
		t.Run(signal.String(), func(t *testing.T) {
			t.Parallel()
			repoRoot := loadFixtureRepo(t, "process-groups")
			var output bytes.Buffer
			cmd := exec.Command(binary, "env", "up", "dev", "--non-interactive")
			cmd.Dir = repoRoot
			cmd.Stdout = &output
			cmd.Stderr = &output
			require.NoError(t, cmd.Start())
			child := childPID(t, filepath.Join(repoRoot, "app"))

			require.NoError(t, cmd.Process.Signal(signal))

			require.NoError(t, cmd.Wait(), output.String())
			assertProcessExits(t, child)
		})
	}
}

func startRepo(t *testing.T, repoRoot string, output io.Writer, args ...string) *exec.Cmd {
	t.Helper()
	binary := hostBinary(t)
	cmd := exec.Command(binary, args...)
	cmd.Dir = repoRoot
	cmd.Stdout, cmd.Stderr = output, output
	require.NoError(t, cmd.Start())
	return cmd
}

func hostBinary(t *testing.T) string {
	t.Helper()
	binary := filepath.Join(t.TempDir(), "rpm")
	output, err := exec.Command("go", "build", "-o", binary, "..").CombinedOutput()
	require.NoError(t, err, string(output))
	return binary
}

func slowCleanupDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "server.sh"), []byte(slowCleanupServer), 0644))
	return dir
}

func startEnvironmentProcess(t *testing.T, ctx context.Context, dir string, command string) envruntime.Process {
	t.Helper()
	runner := envruntime.NewShellProcessRunner("/bin/sh", nil, nil)
	process, err := runner.Start(ctx, envruntime.TargetProcess{Ref: "app:serve", Command: command, WorkingDir: dir}, nil)
	require.NoError(t, err)
	return process
}

func childPID(t *testing.T, dir string) int {
	t.Helper()
	var pid int
	require.Eventually(t, func() bool {
		data, err := os.ReadFile(filepath.Join(dir, "child.pid"))
		if err != nil {
			return false
		}
		pid, err = strconv.Atoi(strings.TrimSpace(string(data)))
		return err == nil
	}, 5*time.Second, 10*time.Millisecond)
	t.Cleanup(func() { _ = syscall.Kill(pid, syscall.SIGKILL) })
	return pid
}

func assertProcessExits(t *testing.T, pid int) {
	t.Helper()
	assert.Eventually(t, func() bool {
		return syscall.Kill(pid, 0) != nil
	}, 2*time.Second, 10*time.Millisecond)
}
