package integration

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const reloadBundle = `name: app
targets:
  - name: generate
    in: [schema]
    out: [generated]
    cmd: mkdir -p generated && cp schema/main.txt generated/main.txt
  - name: app_build
    in: [lib, generated]
    out: [dist]
    deps: [':generate']
    cmd: mkdir -p dist && cp lib/main.txt dist/app
  - name: app_dev
    in: [config]
    env: {LEVEL: info}
    cmd: echo "$LEVEL $EXTRA" >> ../starts; exec sleep 60
    config: {ignore: [config/ignored]}
  - name: api_serve
    in: [config]
    env: {LEVEL: info}
    cmd: echo "$LEVEL $EXTRA" >> ../starts; exec sleep 60
    config:
      ignore: [config/ignored]
      dotenv: {files: [settings/extra.env]}
`

func TestIntegration_DevReloadsOnlyForDeclaredFiles(t *testing.T) {
	shouldSkip(t)
	t.Parallel()
	repo := startReloadRepo(t, nil, "dev", "app:app")

	for _, file := range []string{"config/main.txt", "lib/main.txt", "schema/main.txt"} {
		assert.True(t, repo.reloads(file, "changed"), file)
	}
	for _, file := range []string{"notes.txt", "config/ignored/main.txt", "dist/app", "generated/main.txt"} {
		assert.False(t, repo.reloads(file, "changed"), file)
	}
}

func TestIntegration_EnvironmentReloadsOnlyForDeclaredFiles(t *testing.T) {
	shouldSkip(t)
	t.Parallel()
	repo := startReloadRepo(t, nil, "env", "up", "dev", "--non-interactive")

	for _, file := range []string{"config/main.txt", "settings/extra.env"} {
		assert.True(t, repo.reloads(file, "changed"), file)
	}
	for _, file := range []string{"notes.txt", "config/ignored/main.txt", "lib/main.txt"} {
		assert.False(t, repo.reloads(file, "changed"), file)
	}
}

func TestIntegration_ReloadAppliesDotenvChanges(t *testing.T) {
	shouldSkip(t)
	t.Parallel()
	forEachReloadCommand(t, func(t *testing.T, args []string) {
		repo := startReloadRepo(t, nil, args...)
		assert.Equal(t, "debug", repo.lastStart())

		require.True(t, repo.reloads(".env", "LEVEL=error\nEXTRA=yes\n"))
		assert.Equal(t, "error yes", repo.lastStart())

		require.True(t, repo.reloads(".env", "# LEVEL=error\n"))
		assert.Equal(t, "info", repo.lastStart())
	})
}

func TestIntegration_ReloadStopTimeoutIsConfigurable(t *testing.T) {
	shouldSkip(t)
	t.Parallel()
	forEachReloadCommand(t, func(t *testing.T, args []string) {
		repo := startReloadRepo(t, slowServerFiles("2"), args...)

		assert.True(t, repo.reloads("config/main.txt", "changed"))
		assert.NoFileExists(t, filepath.Join(repo.root, "cleaned"))
	})
}

func TestIntegration_ReloadWaitsForServerAndAppliesChangesOnce(t *testing.T) {
	shouldSkip(t)
	t.Parallel()
	forEachReloadCommand(t, func(t *testing.T, args []string) {
		files := slowServerFiles("1.5")
		files["repo.yml"] = "project:\n  name: reload-files\n"
		repo := startReloadRepo(t, files, args...)

		writeRepoFiles(t, repo.root, map[string]string{"app/config/main.txt": "one"})
		time.Sleep(700 * time.Millisecond)
		writeRepoFiles(t, repo.root, map[string]string{"app/config/main.txt": "two"})
		time.Sleep(4 * time.Second)

		assert.Equal(t, []string{"", "two"}, repo.starts())
		assert.FileExists(t, filepath.Join(repo.root, "cleaned"))
	})
}

func TestIntegration_ExitGivesServersTheFullStopTimeout(t *testing.T) {
	shouldSkip(t)
	t.Parallel()
	forEachReloadCommand(t, func(t *testing.T, args []string) {
		repo := startReloadRepo(t, slowServerFiles("1.5"), args...)

		repo.stop()

		assert.FileExists(t, filepath.Join(repo.root, "cleaned"))
	})
}

func forEachReloadCommand(t *testing.T, test func(t *testing.T, args []string)) {
	for name, args := range map[string][]string{
		"dev": {"dev", "app:app"},
		"env": {"env", "up", "dev", "--non-interactive"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			test(t, args)
		})
	}
}

func slowServerFiles(stopSeconds string) map[string]string {
	target := `
    in: [config]
    cmd: "trap 'sleep ` + stopSeconds + `; echo >> ../cleaned; exit 0' TERM; echo $(cat config/main.txt) >> ../starts; while :; do sleep 0.05; done"
`
	return map[string]string{"app/rpm.yml": "name: app\ntargets:\n  - name: app_dev" + target + "  - name: api_serve" + target}
}

type reloadRepo struct {
	t    *testing.T
	root string
	stop func()
}

func startReloadRepo(t *testing.T, files map[string]string, args ...string) *reloadRepo {
	t.Helper()
	repo := &reloadRepo{t: t, root: t.TempDir()}
	writeRepoFiles(t, repo.root, map[string]string{
		"repo.yml":                    "project:\n  name: reload-files\nstop:\n  reload: 300ms\n",
		".rpm/envs/dev/config.yml":    "version: 1\nname: dev\nlive_reload:\n  enabled: true\ntargets:\n  - ref: app:api_serve\n",
		"app/rpm.yml":                 reloadBundle,
		"app/.env":                    "LEVEL=debug\n",
		"app/settings/extra.env":      "",
		"app/notes.txt":               "",
		"app/config/main.txt":         "",
		"app/config/ignored/main.txt": "",
		"app/lib/main.txt":            "",
		"app/schema/main.txt":         "",
	})
	writeRepoFiles(t, repo.root, files)
	command := startRepo(t, repo.root, nil, args...)
	repo.stop = sync.OnceFunc(func() {
		assert.NoError(t, command.Process.Signal(syscall.SIGTERM))
		_ = command.Wait()
	})
	t.Cleanup(repo.stop)
	require.Eventually(t, func() bool { return len(repo.starts()) == 1 }, 10*time.Second, 10*time.Millisecond)
	time.Sleep(500 * time.Millisecond)
	return repo
}

func (r *reloadRepo) reloads(file, content string) bool {
	r.t.Helper()
	before := len(r.starts())
	writeRepoFiles(r.t, r.root, map[string]string{filepath.Join("app", file): content})
	for deadline := time.Now().Add(1500 * time.Millisecond); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if len(r.starts()) > before {
			time.Sleep(300 * time.Millisecond)
			return assert.Len(r.t, r.starts(), before+1, file)
		}
	}
	return false
}

func (r *reloadRepo) starts() []string {
	data, _ := os.ReadFile(filepath.Join(r.root, "starts"))
	return strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")[:strings.Count(string(data), "\n")]
}

func (r *reloadRepo) lastStart() string {
	starts := r.starts()
	return strings.TrimSpace(starts[len(starts)-1])
}
