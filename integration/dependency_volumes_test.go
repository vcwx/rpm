package integration

import (
	"context"
	"fmt"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/vcwx/rpm/actions"
	rootconfig "github.com/vcwx/rpm/config"
	envruntime "github.com/vcwx/rpm/environments/runtime"
	"github.com/vcwx/rpm/environments/runtime/docker"
)

func TestIntegration_DownRemovesAnonymousVolumes(t *testing.T) {
	t.Parallel()
	shouldSkip(t)
	tests := []struct {
		name          string
		project       string
		repoEnv       string
		keepAnonymous bool
	}{
		{name: "by default", project: "volumes-default"},
		{name: "unless disabled", project: "volumes-kept", repoEnv: "  clean-volumes: false\n", keepAnonymous: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
			defer cancel()
			project := fmt.Sprintf("rpm-test-%s-%d", tt.project, time.Now().UnixNano())
			repoRoot := t.TempDir()
			writeVolumeRepo(t, repoRoot, project, tt.repoEnv)
			repo := rootconfig.NewConfigWithRepoFile(filepath.Join(repoRoot, "repo.yml"))
			_, err := docker.NewCLI(docker.Options{Project: project}).Up(ctx, "dev", &envruntime.Plan{
				Dependencies: []envruntime.Dependency{{Ref: "redis", Name: "redis", Image: "redis:7", Volumes: []string{"/declared"}}},
			})
			require.NoError(t, err)
			declared := volumeAt(t, project+"-dev-redis", "/declared")
			anonymous := volumeAt(t, project+"-dev-redis", "/data")
			defer func() {
				assert.NoError(t, exec.Command("docker", "volume", "rm", "-f", declared, anonymous).Run())
			}()

			err = actions.NewEnvAction(repo, nil, nil).Down(ctx, actions.EnvDownOptions{Blueprint: "dev"})

			require.NoError(t, err)
			volumes := strings.Fields(dockerOutput(t, "volume", "ls", "-q"))
			assert.Contains(t, volumes, declared)
			assert.Equal(t, tt.keepAnonymous, slices.Contains(volumes, anonymous))
		})
	}
}

func TestIntegration_PruneRemovesAnonymousVolumesOfTheBlueprint(t *testing.T) {
	t.Parallel()
	shouldSkip(t)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	env := newVolumeEnvironment(t, "volumes-prune")
	declared, anonymous := env.up(t, ctx, "dev")
	otherDeclared, otherAnonymous := env.up(t, ctx, "other")

	require.ErrorContains(t, env.action.Prune(ctx, actions.EnvPruneOptions{Blueprint: "dev"}), "volume is in use")
	require.NoError(t, env.action.Down(ctx, actions.EnvDownOptions{Blueprint: "dev"}))
	require.NoError(t, env.action.Down(ctx, actions.EnvDownOptions{Blueprint: "other"}))
	require.NoError(t, env.action.Prune(ctx, actions.EnvPruneOptions{Blueprint: "dev"}))

	volumes := strings.Fields(dockerOutput(t, "volume", "ls", "-q"))
	assert.NotContains(t, volumes, anonymous)
	assert.Subset(t, volumes, []string{declared, otherDeclared, otherAnonymous})
	reused, _ := env.up(t, ctx, "dev")
	assert.Equal(t, declared, reused)
}

func TestIntegration_PruneAllRemovesNamedVolumes(t *testing.T) {
	t.Parallel()
	shouldSkip(t)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	env := newVolumeEnvironment(t, "volumes-prune-all")
	declared, anonymous := env.up(t, ctx, "dev")
	require.NoError(t, env.action.Down(ctx, actions.EnvDownOptions{Blueprint: "dev"}))

	runLoggingCommand(t, env.repo.RepoRoot(), "env", "prune", "dev", "--all")

	volumes := strings.Fields(dockerOutput(t, "volume", "ls", "-q"))
	assert.NotContains(t, volumes, anonymous)
	assert.NotContains(t, volumes, declared)
}

type volumeEnvironment struct {
	project string
	repo    *rootconfig.Config
	action  *actions.EnvAction
}

func newVolumeEnvironment(t *testing.T, name string) *volumeEnvironment {
	t.Helper()
	project := fmt.Sprintf("rpm-test-%s-%d", name, time.Now().UnixNano())
	repoRoot := t.TempDir()
	writeVolumeRepo(t, repoRoot, project, "  clean-volumes: false\n")
	repo := rootconfig.NewConfigWithRepoFile(filepath.Join(repoRoot, "repo.yml"))
	return &volumeEnvironment{project: project, repo: repo, action: actions.NewEnvAction(repo, nil, nil)}
}

func (e *volumeEnvironment) up(t *testing.T, ctx context.Context, blueprint string) (string, string) {
	t.Helper()
	_, err := docker.NewCLI(docker.Options{Project: e.project, CacheDir: e.repo.CacheDir()}).Up(ctx, blueprint, &envruntime.Plan{
		Dependencies: []envruntime.Dependency{{Ref: "redis", Name: "redis", Image: "redis:7", Volumes: []string{"/declared"}}},
	})
	require.NoError(t, err)
	container := e.project + "-" + blueprint + "-redis"
	declared, anonymous := volumeAt(t, container, "/declared"), volumeAt(t, container, "/data")
	t.Cleanup(func() {
		_ = exec.Command("docker", "rm", "-f", container).Run()
		_ = exec.Command("docker", "network", "rm", e.project+"-"+blueprint).Run()
		assert.NoError(t, exec.Command("docker", "volume", "rm", "-f", declared, anonymous).Run())
	})
	return declared, anonymous
}

func writeVolumeRepo(t *testing.T, repoRoot string, project string, repoEnv string) {
	t.Helper()
	writeRepoFiles(t, repoRoot, map[string]string{
		"repo.yml":                   "project:\n  name: " + project + "\nenv:\n" + repoEnv + "  deps:\n    - name: redis\n      image: redis:7\n      volumes:\n        - /declared\n",
		".rpm/envs/dev/config.yml":   "version: 1\nname: dev\ndependencies:\n  enabled: true\n  include:\n    - redis\n",
		".rpm/envs/other/config.yml": "version: 1\nname: other\ndependencies:\n  enabled: true\n  include:\n    - redis\n",
	})
}

func volumeAt(t *testing.T, container string, path string) string {
	t.Helper()
	name := dockerOutput(t, "inspect", "-f", `{{range .Mounts}}{{if eq .Destination "`+path+`"}}{{.Name}}{{end}}{{end}}`, container)
	require.NotEmpty(t, name)
	return name
}
