package integration

import (
	"bytes"
	"context"
	"fmt"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/vcwx/rpm/environments/runtime/docker"
)

func TestIntegration_CommandStopTimeoutIsConfigurable(t *testing.T) {
	shouldSkip(t)
	t.Parallel()
	for name, args := range map[string][]string{
		"build": {"build"},
		"env":   {"env", "up", "dev", "--non-interactive"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			command := `"trap '' TERM; echo $$ > child.pid; while :; do sleep 0.05; done"`
			repo := startStoppableRepo(t, "project:\n  name: stop-timeout\nstop:\n  timeout: 500ms\n", `name: app
targets:
  - name: app_build
    cmd: `+command+`
  - name: app_serve
    cmd: `+command+`
`, args...)

			assert.Less(t, repo.stop(t), 5*time.Second)
		})
	}
}

func TestIntegration_DependencyStopTimeoutIsConfigurable(t *testing.T) {
	shouldSkip(t)
	t.Parallel()
	project, container := dependencyContainerProject("stop-timeout")
	t.Cleanup(func() {
		cli := docker.NewCLI(docker.Options{Project: project})
		assert.NoError(t, cli.Down(context.Background(), "dev", dependencyContainerPlan()))
	})
	repo := startStoppableRepo(t, fmt.Sprintf(`project:
  name: %s
env:
  deps:
    - name: web
      image: %s
      stop-timeout: 1s
`, project, dependencyContainerImage), `name: app
env:
  deps: [web]
targets:
  - name: app_serve
    cmd: echo $$ > child.pid; exec sleep 60
`, "env", "up", "dev", "--non-interactive")
	dockerOutput(t, "kill", "--signal", "STOP", container)

	assert.Less(t, repo.stop(t), 8*time.Second)
	assert.Empty(t, dockerOutput(t, "ps", "-aq", "--filter", "name="+container))
}

type stoppableRepo struct {
	cmd    *exec.Cmd
	output *bytes.Buffer
}

func startStoppableRepo(t *testing.T, repoConfig string, bundleConfig string, args ...string) *stoppableRepo {
	t.Helper()
	repoRoot := t.TempDir()
	writeRepoFiles(t, repoRoot, map[string]string{
		"repo.yml":                 repoConfig,
		"app/rpm.yml":              bundleConfig,
		".rpm/envs/dev/config.yml": "version: 1\nname: dev\ntargets:\n  - ref: app:app_serve\ndependencies:\n  enabled: true\n",
	})
	output := &bytes.Buffer{}
	repo := &stoppableRepo{cmd: startRepo(t, repoRoot, output, args...), output: output}
	t.Cleanup(func() { _ = repo.cmd.Process.Kill() })
	waitForFile(t, t.Context(), filepath.Join(repoRoot, "app", "child.pid"))
	childPID(t, filepath.Join(repoRoot, "app"))
	return repo
}

func (r *stoppableRepo) stop(t *testing.T) time.Duration {
	t.Helper()
	start := time.Now()
	require.NoError(t, r.cmd.Process.Signal(syscall.SIGTERM))
	_ = r.cmd.Wait()
	t.Log(r.output.String())
	return time.Since(start)
}
