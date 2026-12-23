package integration

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	rpmexec "github.com/vcwx/rpm/exec"
)

const interruptKey = "\x03"

func TestIntegration_TerminationStopsBuildCommandsInTerminal(t *testing.T) {
	shouldSkip(t)
	t.Parallel()
	repoRoot := terminalRepo(t, `
  - name: app_build
    cmd: sh -c 'echo $$ > child.pid; exec sleep 60'; echo done
`)
	rpm, _ := startInTerminal(t, repoRoot, "build")
	child := childPID(t, filepath.Join(repoRoot, "app"))

	require.NoError(t, rpm.signal(syscall.SIGTERM))

	rpm.requireExit(t)
	assertProcessExits(t, child)
}

func TestIntegration_InterruptKeyLetsBuildCommandsCleanUp(t *testing.T) {
	shouldSkip(t)
	t.Parallel()
	for command, signal := range map[string]string{
		"sh server.sh":                             "INT",
		"sh server.sh; touch continued":            "INT",
		"timeout 60 sh server.sh; touch continued": "TERM",
		"setsid -w sh server.sh; touch continued":  "TERM",
	} {
		for _, shell := range []string{"/bin/sh", "bash"} {
			t.Run(filepath.Base(shell)+" "+command, func(t *testing.T) {
				t.Parallel()
				repoRoot := terminalRepo(t, "\n  - name: app_build\n    cmd: "+command+"\n")
				appDir := filepath.Join(repoRoot, "app")
				require.NoError(t, os.WriteFile(filepath.Join(repoRoot, "repo.yml"), []byte("project:\n  name: terminal\nshell: "+shell+"\n"), 0644))
				require.NoError(t, os.WriteFile(filepath.Join(appDir, "server.sh"), []byte(`trap "sleep 0.5 && echo graceful > stopped; exit 0" `+signal+`; echo $$ > child.pid; while :; do sleep 0.05; done`), 0644))
				rpm, terminal := startInTerminal(t, repoRoot, "build")
				server := childPID(t, appDir)
				waitForInterruptHandlers(t, rpm.cmd.Process.Pid, server)

				_, err := terminal.WriteString(interruptKey)
				require.NoError(t, err)

				rpm.requireExit(t)
				assertProcessExits(t, server)
				assert.Equal(t, "graceful\n", readFile(t, filepath.Join(appDir, "stopped")))
				assert.NoFileExists(t, filepath.Join(appDir, "continued"))
			})
		}
	}
}

func TestIntegration_InterruptKeyStopsWorkersThatOutliveTheirShell(t *testing.T) {
	shouldSkip(t)
	t.Parallel()
	repoRoot := terminalRepo(t, `
  - name: app_build
    cmd: sleep 60 & echo $! > child.pid; wait
`)
	require.NoError(t, os.WriteFile(filepath.Join(repoRoot, "repo.yml"), []byte("project:\n  name: terminal\nstop:\n  interrupt: 200ms\n"), 0644))
	session := exec.Command("sh", "-c", `trap : INT; "$0" build; touch finished; sleep 60`, hostBinary(t))
	_, terminal := startCommandInTerminal(t, repoRoot, session)
	worker := childPID(t, filepath.Join(repoRoot, "app"))

	_, err := terminal.WriteString(interruptKey)
	require.NoError(t, err)

	waitForFile(t, t.Context(), filepath.Join(repoRoot, "finished"))
	assertProcessExits(t, worker)
}

func TestIntegration_BlockingTargetsPromptInTerminal(t *testing.T) {
	shouldSkip(t)
	t.Parallel()
	repoRoot := terminalRepo(t, `
  - name: login
    cmd: touch asked; read answer < /dev/tty; echo "$answer" > answer
  - name: api_serve
    cmd: echo $$ > child.pid; exec sleep 60
`)
	envDir := filepath.Join(repoRoot, ".rpm", "envs", "dev")
	require.NoError(t, os.MkdirAll(envDir, 0755))
	require.NoError(t, os.WriteFile(filepath.Join(envDir, "config.yml"), []byte("version: 1\nname: dev\nbefore:\n  - app:login\ntargets:\n  - ref: app:api_serve\n"), 0644))
	rpm, terminal := startInTerminal(t, repoRoot, "env", "up", "dev", "--non-interactive", "--no-reload")
	waitForFile(t, t.Context(), filepath.Join(repoRoot, "app", "asked"))

	_, err := terminal.WriteString("yes\n")
	require.NoError(t, err)

	server := childPID(t, filepath.Join(repoRoot, "app"))
	assert.Equal(t, "yes\n", readFile(t, filepath.Join(repoRoot, "app", "answer")))
	_, err = terminal.WriteString(interruptKey)
	require.NoError(t, err)
	rpm.requireExit(t)
	assertProcessExits(t, server)
}

func TestIntegration_ZombieChildrenDoNotDelayStop(t *testing.T) {
	shouldSkip(t)
	if os.Getenv("RPM_TEST_ADOPTS_ORPHANS") == "" {
		cmd := exec.Command(os.Args[0], "-test.run=^"+t.Name()+"$", "-test.count=1")
		cmd.Env = append(os.Environ(), "RPM_TEST_ADOPTS_ORPHANS=1")
		output, err := cmd.CombinedOutput()
		require.NoError(t, err, string(output))
		return
	}
	const setChildSubreaper = 36
	_, _, errno := syscall.RawSyscall(syscall.SYS_PRCTL, setChildSubreaper, 1, 0)
	require.Zero(t, errno)
	dir := t.TempDir()
	process, err := rpmexec.StartProcess(context.Background(), backgroundChildCommand, &rpmexec.ShellOptions{WorkDir: dir})
	require.NoError(t, err)
	child := childPID(t, dir)
	start := time.Now()

	process.Stop(context.Background())

	assert.Less(t, time.Since(start), 5*time.Second)
	assert.NoError(t, syscall.Kill(child, 0))
}

type terminalCommand struct {
	cmd    *exec.Cmd
	exited chan struct{}
}

func (c *terminalCommand) signal(signal syscall.Signal) error {
	return c.cmd.Process.Signal(signal)
}

func (c *terminalCommand) requireExit(t *testing.T) {
	t.Helper()
	select {
	case <-c.exited:
	case <-time.After(15 * time.Second):
		t.Fatal("rpm did not exit")
	}
}

func waitForInterruptHandlers(t *testing.T, rpm int, child int) {
	t.Helper()
	status := regexp.MustCompile(`(?s)PPid:\t(\d+).*SigCgt:\t(\w+)`)
	require.Eventually(t, func() bool {
		for pid := child; ; {
			data, err := os.ReadFile(fmt.Sprintf("/proc/%d/status", pid))
			fields := status.FindSubmatch(data)
			if err != nil || fields == nil {
				return false
			}
			caught, err := strconv.ParseUint(string(fields[2]), 16, 64)
			if err != nil {
				return false
			}
			group, err := syscall.Getpgid(pid)
			if err != nil || pid != child && group == rpm && caught&(1<<(syscall.SIGINT-1)) == 0 {
				return false
			}
			if pid, err = strconv.Atoi(string(fields[1])); err != nil || pid == rpm {
				return err == nil
			}
		}
	}, 5*time.Second, 5*time.Millisecond)
}

func startInTerminal(t *testing.T, repoRoot string, args ...string) (*terminalCommand, *os.File) {
	t.Helper()
	return startCommandInTerminal(t, repoRoot, exec.Command(hostBinary(t), args...))
}

func startCommandInTerminal(t *testing.T, repoRoot string, cmd *exec.Cmd) (*terminalCommand, *os.File) {
	t.Helper()
	controller, err := os.OpenFile("/dev/ptmx", os.O_RDWR|syscall.O_NOCTTY, 0)
	require.NoError(t, err)
	t.Cleanup(func() { _ = controller.Close() })
	var locked, number int32
	terminalControl(t, controller, syscall.TIOCSPTLCK, &locked)
	terminalControl(t, controller, syscall.TIOCGPTN, &number)
	terminal, err := os.OpenFile(fmt.Sprintf("/dev/pts/%d", number), os.O_RDWR|syscall.O_NOCTTY, 0)
	require.NoError(t, err)

	cmd.Dir = repoRoot
	cmd.Env = append(os.Environ(), "TERM=dumb")
	cmd.Stdin, cmd.Stdout, cmd.Stderr = terminal, terminal, terminal
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true}
	require.NoError(t, cmd.Start())
	require.NoError(t, terminal.Close())
	command := &terminalCommand{cmd: cmd, exited: make(chan struct{})}
	go func() { _, _ = io.Copy(io.Discard, controller) }()
	go func() {
		_ = cmd.Wait()
		close(command.exited)
	}()
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		<-command.exited
	})
	return command, controller
}

func terminalControl(t *testing.T, terminal *os.File, request uintptr, value *int32) {
	t.Helper()
	connection, err := terminal.SyscallConn()
	require.NoError(t, err)
	var errno syscall.Errno
	require.NoError(t, connection.Control(func(fd uintptr) {
		_, _, errno = syscall.Syscall(syscall.SYS_IOCTL, fd, request, uintptr(unsafe.Pointer(value)))
	}))
	require.Zero(t, errno)
}

func terminalRepo(t *testing.T, targets string) string {
	t.Helper()
	repoRoot := t.TempDir()
	writeRepoFiles(t, repoRoot, map[string]string{
		"repo.yml":    "project:\n  name: terminal\n",
		"app/rpm.yml": "name: app\ntargets:" + targets,
	})
	return repoRoot
}
