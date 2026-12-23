package integration

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	rpmexec "github.com/vcwx/rpm/exec"
)

func TestIntegration_BuildReactsToInheritedEnvironment(t *testing.T) {
	configs := func(repoMode string, bundleMode string) map[string]string {
		return map[string]string{
			"repo.yml":    "project:\n  name: environment\nenv:\n  vars:\n    REPO_MODE: " + repoMode + "\n",
			"app/rpm.yml": "name: app\nenv:\n  variables:\n    BUNDLE_MODE: " + bundleMode + "\ntargets:\n  - name: app_build\n    cmd: 'true'\n",
		}
	}
	tests := []struct {
		name    string
		changed map[string]string
	}{
		{name: "repository variable", changed: configs("release", "debug")},
		{name: "bundle variable", changed: configs("debug", "release")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repoRoot := t.TempDir()
			write := func(files map[string]string) {
				for path, content := range files {
					path = filepath.Join(repoRoot, path)
					require.NoError(t, os.MkdirAll(filepath.Dir(path), 0755))
					require.NoError(t, os.WriteFile(path, []byte(content), 0644))
				}
			}
			write(configs("debug", "debug"))
			assert.Equal(t, []string{"app:app_build"}, runBuild(t, repoRoot, "app:app_build").Executed)
			assert.Equal(t, []string{"app:app_build"}, runBuild(t, repoRoot, "app:app_build").Skipped)

			write(tt.changed)

			assert.Equal(t, []string{"app:app_build"}, runBuild(t, repoRoot, "app:app_build").Executed)
		})
	}
}

func TestIntegration_BuildReactsToDotenvFiles(t *testing.T) {
	shouldSkip(t)

	const targetID = "app:app_build"
	tests := []struct {
		name     string
		dotenv   string
		changed  map[string]string
		rebuilds bool
	}{
		{name: "changed value", dotenv: "{}", changed: map[string]string{"app/.env": "TOKEN=changed-secret"}, rebuilds: true},
		{name: "new file matching a configured glob", dotenv: "{files: ['env/*.env']}", changed: map[string]string{"app/env/local.env": "TOKEN=changed-secret"}, rebuilds: true},
		{name: "changed comment", dotenv: "{}", changed: map[string]string{"app/.env": "# note\nTOKEN=first-secret"}},
		{name: "changed dependency port", dotenv: "{}", changed: map[string]string{"app/.env": rpmexec.DependencyEnvBegin + "\nDB_PORT=49152\n" + rpmexec.DependencyEnvEnd + "\nTOKEN=first-secret"}},
		{name: "changed value below dependency ports", dotenv: "{}", changed: map[string]string{"app/.env": rpmexec.DependencyEnvBegin + "\nTOKEN=first-secret\n" + rpmexec.DependencyEnvEnd + "\nTOKEN=changed-secret"}, rebuilds: true},
		{name: "disabled", dotenv: "{enabled: false}", changed: map[string]string{"app/.env": "TOKEN=changed-secret"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repoRoot := t.TempDir()
			writeRepoFiles(t, repoRoot, map[string]string{
				"repo.yml":    "project:\n  name: dotenv\n",
				"app/rpm.yml": "name: app\ntargets:\n  - name: app_build\n    cmd: 'true'\n    config:\n      dotenv: " + tt.dotenv + "\n",
				"app/.env":    "TOKEN=first-secret",
			})
			assert.Equal(t, []string{targetID}, runBuild(t, repoRoot, targetID).Executed)
			assert.Equal(t, []string{targetID}, runBuild(t, repoRoot, targetID).Skipped)

			writeRepoFiles(t, repoRoot, tt.changed)

			result := runBuild(t, repoRoot, targetID)
			if tt.rebuilds {
				assert.Equal(t, []string{targetID}, result.Executed)
			} else {
				assert.Equal(t, []string{targetID}, result.Skipped)
			}
			assert.NotContains(t, readBuildCache(t, repoRoot), "secret")
		})
	}
}
