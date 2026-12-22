package integration

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/urfave/cli/v2"
	"github.com/vcwx/rpm/cmd"
)

func TestIntegration_DevReportsFailedTarget(t *testing.T) {
	repoRoot := devFailuresRepo(t)

	err := runDev(t.Context(), repoRoot, "app:broken", "app:server")

	var exit cli.ExitCoder
	require.ErrorAs(t, err, &exit)
	assert.Equal(t, 1, exit.ExitCode())
	log := readFile(t, oneLogFile(t, filepath.Join(repoRoot, "log", "rpm", "dev")))
	assert.Contains(t, log, `"level":"error","target":"app:broken_dev","error":"command exited with status 3"`)
	assert.NotContains(t, log, `"level":"error","target":"app:server_dev"`)
}

func TestIntegration_DevSucceedsWhenInterrupted(t *testing.T) {
	repoRoot := devFailuresRepo(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	go func() {
		for ctx.Err() == nil {
			if _, err := os.Stat(filepath.Join(repoRoot, "app", "started")); err == nil {
				cancel()
			}
			time.Sleep(20 * time.Millisecond)
		}
	}()

	err := runDev(ctx, repoRoot, "app:server")

	require.NoError(t, err)
	assert.NotContains(t, readFile(t, oneLogFile(t, filepath.Join(repoRoot, "log", "rpm", "dev"))), `"level":"error"`)
}

func devFailuresRepo(t *testing.T) string {
	t.Helper()
	repoRoot := t.TempDir()
	writeRepoFiles(t, repoRoot, map[string]string{
		"repo.yml": "project:\n  name: dev-failures\nlogs:\n  enabled: true\n",
		"app/rpm.yml": `name: app
targets:
  - name: broken_dev
    cmd: until test -f started; do sleep 0.05; done; exit 3
    config:
      reload: false
  - name: server_dev
    cmd: touch started; exec sleep 30
    config:
      reload: false
`,
	})
	return repoRoot
}

func runDev(ctx context.Context, repoRoot string, targets ...string) error {
	app := cmd.NewApp()
	app.ExitErrHandler = func(*cli.Context, error) {}
	return app.RunContext(ctx, append([]string{"rpm", "--config", filepath.Join(repoRoot, "repo.yml"), "dev"}, targets...))
}
