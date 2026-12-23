package integration

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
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

func TestIntegration_WatcherSelectsFilesInsideAndOutsideTheBundle(t *testing.T) {
	shouldSkip(t)
	t.Parallel()
	tests := []struct {
		name     string
		repo     string
		bundle   string
		in       string
		ignore   string
		file     string
		reported bool
	}{
		{name: "ignored in folder next to bundle", in: "src, ../shared", ignore: "dist", file: "apps/shared/a/dist/out.js", reported: false},
		{name: "ignored in folder at repository root", in: "src, '//libs/shared/**/*.js'", ignore: "dist", file: "libs/shared/dist/out.js", reported: false},
		{name: "other file in folder next to bundle", in: "src, ../shared", ignore: "dist", file: "apps/shared/out.js", reported: true},
		{name: "ignored place at repository root", in: "'//libs'", ignore: "'//libs/shared/dist'", file: "libs/shared/dist/out.js", reported: false},
		{name: "same name in another place", in: "'//libs'", ignore: "'//libs/shared/dist'", file: "libs/other/dist/out.js", reported: true},
		{name: "ignored place next to bundle", in: "../shared", ignore: "../shared/dist", file: "apps/shared/dist/out.js", reported: false},
		{name: "ignored path below bundle", in: "assets", ignore: "assets/dist", file: "apps/web/assets/dist/app.js", reported: false},
		{name: "ignored path with leading slash", in: "'.'", ignore: "/build", file: "apps/web/build/dev/app.js", reported: false},
		{name: "ignored name at any depth in bundle", in: "src", ignore: "dist", file: "apps/web/src/a/dist/out.js", reported: false},

		{name: "bundle has ignored name", bundle: "packages/test", in: "src, '//go.mod'", ignore: "test", file: "packages/test/src/main.go", reported: true},
		{name: "bundle in repository pattern has ignored name", bundle: "packages/test", in: "'//**/*.proto'", ignore: "test", file: "packages/test/src/main.proto", reported: true},
		{name: "folder above bundle has ignored name", bundle: "packages/test", in: "'//**/*.proto'", ignore: "packages", file: "packages/test/src/main.proto", reported: true},
		{name: "ignored in repository pattern", bundle: "packages/test", in: "'//**/*.proto'", ignore: "test", file: "packages/other/test/main.proto", reported: false},
		{name: "ignored in bundle of repository pattern", bundle: "packages/test", in: "'//**/*.proto'", ignore: "test", file: "packages/test/src/test/main.proto", reported: false},

		{name: "template braces", in: "'{{slug}}/**'", file: "apps/web/{{slug}}/main.py", reported: true},
		{name: "ignored template braces", in: "'{{slug}}'", ignore: "'{name}'", file: "apps/web/{{slug}}/{name}/main.py", reported: false},
		{name: "alternatives with different depths", in: "'{lib,assets/data}/seeds/**'", file: "apps/web/lib/seeds/a/one.sql", reported: true},
		{name: "ignored alternatives", in: "src", ignore: "'*.{log,tmp}'", file: "apps/web/src/a/out.tmp", reported: false},

		{name: "class in repository path", repo: "p[wip]", in: "src, '//libs/**/*.js'", file: "libs/a/out.js", reported: true},
		{name: "braces in repository path", repo: "p{x}", in: "src", file: "apps/web/src/main.go", reported: true},
		{name: "alternatives in repository path", repo: "p{a,b}", in: "", file: "apps/web/src/main.go", reported: true},
		{name: "single file in special repository path", repo: "p*?", in: "go.sum", file: "apps/web/go.sum", reported: true},
		{name: "ignored in special repository path", repo: "p[wip]{x}", in: "src, '//libs'", ignore: "dist", file: "libs/dist/out.js", reported: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			bundle := tt.bundle
			if bundle == "" {
				bundle = "apps/web"
			}
			root := filepath.Join(t.TempDir(), tt.repo)
			watch := watchBundle(t, root, bundle, tt.in, tt.ignore, time.Millisecond, tt.file)

			watch.write(tt.file)

			assert.Equal(t, tt.reported, len(watch.changes()) > 0)
		})
	}
}

func TestIntegration_WatcherReportsFilesMovedAway(t *testing.T) {
	shouldSkip(t)
	t.Parallel()
	tests := []struct {
		name     string
		move     string
		reported bool
	}{
		{name: "file", move: "apps/web/lib/users/user.go", reported: true},
		{name: "folder with files", move: "apps/web/lib/users", reported: true},
		{name: "watched folder", move: "apps/web/lib", reported: true},
		{name: "file outside patterns", move: "apps/web/lib/users/notes.txt", reported: false},
		{name: "folder without files", move: "apps/web/lib/docs", reported: false},
		{name: "unrelated folder", move: "apps/web/assets", reported: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			watch := watchBundle(t, root, "apps/web", "'lib/**/*.go'", "", time.Millisecond,
				"apps/web/lib/users/user.go", "apps/web/lib/users/notes.txt", "apps/web/lib/docs/readme.md", "apps/web/assets/app.go")

			require.NoError(t, os.Rename(filepath.Join(root, tt.move), filepath.Join(t.TempDir(), "moved")))

			assert.Equal(t, tt.reported, len(watch.changes()) > 0)
		})
	}
}

func TestIntegration_WatcherIgnoresFolderAfterItWasMovedAway(t *testing.T) {
	shouldSkip(t)
	t.Parallel()
	root := t.TempDir()
	moved := filepath.Join(t.TempDir(), "moved")
	watch := watchBundle(t, root, "app", "'lib/**/*.go'", "", time.Millisecond, "app/lib/users/queries/user.go")
	require.NoError(t, os.Rename(filepath.Join(root, "app/lib"), moved))
	require.NotEmpty(t, watch.changes())

	require.NoError(t, os.WriteFile(filepath.Join(moved, "users/queries/user.go"), []byte("two"), 0644))

	assert.Empty(t, watch.changes())
}

func TestIntegration_WatcherFollowsFoldersThatAreCreatedAfterStartup(t *testing.T) {
	shouldSkip(t)
	t.Parallel()
	for _, in := range []string{"gen/proto/v1", "'gen/proto/v1/*.go'", "gen/proto/v1/user.go", "'gen/*/v1/*.go'", "'//app/gen/proto/v1'"} {
		t.Run(in, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			file := "app/gen/proto/v1/user.go"
			watch := watchBundle(t, root, "app", in, "", time.Millisecond)

			for range 3 {
				watch.write("app/gen/notes.txt")
				watch.write("app/gen/other/v2/user.go")
				require.Empty(t, watch.changes())
				watch.write(file)
				require.Contains(t, watch.changes(), file)
				watch.write(file)
				require.Contains(t, watch.changes(), file)
				require.NoError(t, os.RemoveAll(filepath.Join(root, "app/gen")))
				require.NotEmpty(t, watch.changes())
			}
			require.NoError(t, os.MkdirAll(filepath.Join(root, "app/gen/proto/v1"), 0755))
			watch.changes()
			require.NoError(t, os.RemoveAll(filepath.Join(root, "app/gen")))
			watch.write(file)
			watch.changes()
			watch.write(file)
			assert.Contains(t, watch.changes(), file)
		})
	}
}

func TestIntegration_WatcherReportsAtomicSaveOnce(t *testing.T) {
	shouldSkip(t)
	t.Parallel()
	for _, in := range []string{"lib", "'lib/**/*.go'"} {
		t.Run(in, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			watch := watchBundle(t, root, "app", in, "", 100*time.Millisecond, "app/lib/user.go")
			temporary := filepath.Join(root, "app/lib/.user.go.tmp")
			require.NoError(t, os.WriteFile(temporary, []byte("two"), 0644))

			require.NoError(t, os.Rename(temporary, filepath.Join(root, "app/lib/user.go")))

			assert.Equal(t, []string{"app/lib/user.go"}, watch.changes())
		})
	}
}

type bundleWatch struct {
	t        *testing.T
	root     string
	folder   string
	debounce time.Duration
	reported chan string
	markers  int
}

func watchBundle(t *testing.T, root, bundle, in, ignore string, debounce time.Duration, files ...string) *bundleWatch {
	t.Helper()
	watch := &bundleWatch{t: t, root: root, folder: bundle, debounce: debounce, reported: make(chan string, 100)}
	if in != "" {
		in += ", '//markers'"
		watch.folder = "markers"
		require.NoError(t, os.MkdirAll(filepath.Join(root, "markers"), 0755))
	}
	watch.writeContent("repo.yml", "project:\n  name: watch\n")
	watch.writeContent(filepath.Join(bundle, "rpm.yml"), "name: app\ntargets:\n  - name: api_serve\n    in: ["+in+"]\n    cmd: 'true'\n    config:\n      ignore: ["+ignore+"]\n")
	for _, file := range files {
		watch.write(file)
	}
	plan, err := envspec.Resolve(config.NewConfigWithRepoFile(filepath.Join(root, "repo.yml")), &models.EnvironmentBlueprint{
		Name:    "dev",
		Targets: []models.EnvironmentTarget{{Ref: "app:api_serve"}},
	})
	require.NoError(t, err)
	selected := plan.Targets[0].Watch
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- envruntime.NewWatcherFactory().Watch(ctx, []envruntime.Watch{{Target: "app:api_serve", Roots: selected.Roots, Ignore: selected.Ignore}}, debounce, func(change reload.Change) {
			reported, err := filepath.Rel(root, change.Path)
			assert.NoError(t, err)
			watch.reported <- reported
		})
	}()
	t.Cleanup(func() {
		cancel()
		assert.NoError(t, <-done)
	})
	require.Eventually(t, func() bool {
		marker := watch.mark()
		for {
			select {
			case path := <-watch.reported:
				if path == marker {
					return true
				}
			case <-time.After(debounce + 50*time.Millisecond):
				return false
			}
		}
	}, 10*time.Second, time.Millisecond)
	return watch
}

func (w *bundleWatch) write(path string) {
	w.writeContent(path, time.Now().String())
}

func (w *bundleWatch) writeContent(path, content string) {
	path = filepath.Join(w.root, path)
	require.NoError(w.t, os.MkdirAll(filepath.Dir(path), 0755))
	require.NoError(w.t, os.WriteFile(path, []byte(content), 0644))
}

func (w *bundleWatch) mark() string {
	w.markers++
	marker := fmt.Sprintf("%s/marker%d", w.folder, w.markers)
	w.write(marker)
	return marker
}

func (w *bundleWatch) changes() []string {
	w.t.Helper()
	time.Sleep(w.debounce + 50*time.Millisecond)
	marker := w.mark()
	var changes []string
	for {
		select {
		case path := <-w.reported:
			if path == marker {
				return changes
			}
			if !strings.HasPrefix(path, w.folder+"/marker") {
				changes = append(changes, path)
			}
		case <-time.After(10 * time.Second):
			require.Fail(w.t, "watcher stopped reporting changes")
		}
	}
}
