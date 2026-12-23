package integration

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/vcwx/rpm/config"
	envruntime "github.com/vcwx/rpm/environments/runtime"
	envspec "github.com/vcwx/rpm/environments/spec"
	"github.com/vcwx/rpm/models"
	"github.com/vcwx/rpm/reload"
)

func TestIntegration_WatcherReportsFilesSelectedByTarget(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		pattern  string
		ignore   string
		file     string
		reported bool
	}{
		{name: "any depth", pattern: "lib/**/*.go", file: "app/lib/api/users/user.go", reported: true},
		{name: "zero directories", pattern: "lib/**/*.go", file: "app/lib/api.go", reported: true},
		{name: "files in one directory", pattern: "config/*.yml", file: "app/config/dev.yml", reported: true},
		{name: "single file", pattern: "go.mod", file: "app/go.mod", reported: true},
		{name: "directory", pattern: "lib", file: "app/lib/api/users/user.go", reported: true},
		{name: "other extension", pattern: "lib/**/*.go", file: "app/lib/api/users/user.txt", reported: false},
		{name: "next to single file", pattern: "go.mod", file: "app/go.sum", reported: false},
		{name: "ignored directory", pattern: "lib", ignore: "api", file: "app/lib/api/users/user.go", reported: false},
		{name: "ignored extension at any depth", pattern: "lib", ignore: "'**/*.log'", file: "app/lib/api/users/output.log", reported: false},
		{name: "repository root", pattern: "//shared/**/*.go", file: "shared/lib/user.go", reported: true},
		{name: "ignored nested directory", pattern: "assets", ignore: "assets/dist", file: "app/assets/dist/app.js", reported: false},
		{name: "similar name is not ignored", pattern: "lib", ignore: "test", file: "app/lib/api/latest.go", reported: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			root := filepath.Join(t.TempDir(), "repo-test")
			write := func(path string, content string) {
				path = filepath.Join(root, path)
				require.NoError(t, os.MkdirAll(filepath.Dir(path), 0755))
				require.NoError(t, os.WriteFile(path, []byte(content), 0644))
			}
			write("repo.yml", "project:\n  name: watch\n")
			write("app/rpm.yml", "name: app\ntargets:\n  - name: api_serve\n    in: ['"+tt.pattern+"']\n    cmd: 'true'\n    config:\n      ignore: ["+tt.ignore+"]\n")
			write(tt.file, "one")
			plan, err := envspec.Resolve(config.NewConfigWithRepoFile(filepath.Join(root, "repo.yml")), &models.EnvironmentBlueprint{
				Name:    "dev",
				Targets: []models.EnvironmentTarget{{Ref: "app:api_serve"}},
			})
			require.NoError(t, err)
			watch := plan.Targets[0].Watch
			reported := make(chan string, 100)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			done := make(chan error, 1)
			go func() {
				done <- envruntime.NewWatcherFactory().Watch(ctx, []envruntime.Watch{{Target: "app:api_serve", Roots: watch.Roots, Ignore: watch.Ignore}}, time.Millisecond, func(change reload.Change) {
					reported <- change.Path
				})
			}()

			changed := func() bool {
				write(tt.file, time.Now().String())
				select {
				case actual := <-reported:
					assert.Equal(t, filepath.Join(root, tt.file), actual)
					return true
				case <-time.After(50 * time.Millisecond):
					return false
				}
			}
			if tt.reported {
				require.Eventually(t, changed, 5*time.Second, 10*time.Millisecond)
			} else {
				require.Never(t, changed, 500*time.Millisecond, 10*time.Millisecond)
			}
			cancel()
			require.NoError(t, <-done)
		})
	}
}

func TestIntegration_WatcherReportsFilesInNewDirectories(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	prepared := filepath.Join(t.TempDir(), "users")
	require.NoError(t, os.MkdirAll(filepath.Join(root, "lib"), 0755))
	require.NoError(t, os.MkdirAll(filepath.Join(prepared, "queries"), 0755))
	require.NoError(t, os.WriteFile(filepath.Join(prepared, "queries", "active.go"), []byte("one"), 0644))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	reported := make(chan string, 100)
	done := make(chan error, 1)
	go func() {
		done <- envruntime.NewWatcherFactory().Watch(ctx, []envruntime.Watch{{Target: "app:api_serve", Roots: []string{filepath.Join(root, "lib/**/*.go")}}}, time.Millisecond, func(change reload.Change) {
			reported <- change.Path
		})
	}()
	require.Eventually(t, func() bool {
		require.NoError(t, os.WriteFile(filepath.Join(root, "lib", "ready.go"), []byte(time.Now().String()), 0644))
		select {
		case <-reported:
			return true
		case <-time.After(50 * time.Millisecond):
			return false
		}
	}, 5*time.Second, 10*time.Millisecond)

	require.NoError(t, os.Rename(prepared, filepath.Join(root, "lib", "users")))

	require.Eventually(t, func() bool {
		return <-reported == filepath.Join(root, "lib/users/queries/active.go")
	}, 5*time.Second, 10*time.Millisecond)
	cancel()
	require.NoError(t, <-done)
}
