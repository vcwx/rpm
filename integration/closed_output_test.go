package integration

import (
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestIntegration_ClosedOutputDoesNotPreventTeardown(t *testing.T) {
	t.Parallel()
	shouldSkip(t)
	binary := buildRpmBinary(t)
	repoRoot := loadFixtureRepo(t, "process-groups")
	reader, writer, err := os.Pipe()
	require.NoError(t, err)
	defer func() { _ = reader.Close() }()
	cmd := exec.Command(binary, "env", "up", "dev", "--non-interactive")
	cmd.Dir = repoRoot
	cmd.Stdout = writer
	cmd.Stderr = writer
	require.NoError(t, cmd.Start())
	require.NoError(t, writer.Close())
	child := childPID(t, filepath.Join(repoRoot, "app"))

	require.NoError(t, reader.Close())
	require.NoError(t, cmd.Process.Signal(syscall.SIGINT))

	require.NoError(t, cmd.Wait())
	assertProcessExits(t, child)
}
