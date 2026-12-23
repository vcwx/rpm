package integration

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const slowServer = "trap 'sleep 0.4; exit 0' TERM; cat dist/app > ../running; echo >> ../$NAME; while :; do sleep 0.05; done"

func TestIntegration_DevBuildsOnceWhenBuildWritesIntoBundle(t *testing.T) {
	shouldSkip(t)
	dev := startDev(t, map[string]string{
		"app/main.txt": "one",
		"app/rpm.yml": `name: app
targets:
  - name: app_build
    in: ['**/*']
    out: [dist]
    cmd: |
      mkdir -p dist node_modules tmp
      cp main.txt dist/app
      date +%N | tee dist/stamp node_modules/stamp > tmp/stamp
      echo generated > generated.txt
      echo >> ../builds
  - name: api_dev
    env: {NAME: api}
    cmd: "` + slowServer + `"
    config: {ignore: [tmp]}
  - name: web_dev
    env: {NAME: web}
    cmd: "` + slowServer + `"
    config: {ignore: [tmp]}
`,
	})
	dev.waitForReload("app/warmup.txt", "api", "web")
	builds, api, web := dev.lines("builds"), dev.lines("api"), dev.lines("web")

	dev.write("app/main.txt", "two")

	require.Eventually(t, func() bool { return dev.lines("api") > api && dev.lines("web") > web }, 10*time.Second, 10*time.Millisecond)
	assert.Never(t, func() bool {
		return dev.lines("builds") != builds+1 || dev.lines("api") != api+1 || dev.lines("web") != web+1
	}, time.Second, 10*time.Millisecond)
	assert.Equal(t, "two", dev.read("running"))
}

func TestIntegration_DevBuildsChangeSavedDuringBuild(t *testing.T) {
	shouldSkip(t)
	for _, first := range []string{"working", "broken"} {
		t.Run(first, func(t *testing.T) {
			dev := startDev(t, map[string]string{
				"app/src/main.txt": "one",
				"app/rpm.yml": `name: app
targets:
  - name: app_build
    in: [src]
    out: [dist]
    cmd: |
      cat src/main.txt > ../building
      grep -q -e working -e broken ../building && sleep 0.5
      if grep -q broken ../building; then exit 1; fi
      mkdir -p dist
      cp ../building dist/app
  - name: app_dev
    cmd: cat dist/app > ../running; echo >> ../starts; exec sleep 60
`,
			})
			dev.waitForReload("app/warmup.txt", "starts")

			dev.write("app/src/main.txt", first)
			require.Eventually(t, func() bool { return dev.read("building") == first }, 10*time.Second, 5*time.Millisecond)
			dev.write("app/src/main.txt", "last")

			assert.Eventually(t, func() bool { return dev.read("running") == "last" }, 5*time.Second, 10*time.Millisecond)
		})
	}
}

func TestIntegration_DevBuildsEveryChangeSavedDuringBuilds(t *testing.T) {
	shouldSkip(t)
	const build = "cat src/main.txt > ../building; sleep 0.4; cp ../building ../built"
	const server = "cat ../built > ../running; echo >> ../starts; exec sleep 60"
	for name, targets := range map[string]string{
		"declared input": `
  - name: app_build
    in: [src]
    cmd: ` + build + `
  - name: app_dev
    cmd: ` + server + `
`,
		"no declared inputs": `
  - name: app_build
    cmd: ` + build + `
  - name: app_dev
    cmd: ` + server + `
`,
		"input of dependency": `
  - name: generate
    in: [src]
    cmd: ` + build + `
  - name: app_build
    in: [generated]
    deps: [':generate']
    cmd: "true"
  - name: app_dev
    cmd: ` + server + `
`,
		"input ignored by other server": `
  - name: app_build
    in: [src]
    cmd: ` + build + `
  - name: app_dev
    cmd: ` + server + `
    config: {ignore: [web]}
  - name: web_dev
    cmd: exec sleep 60
    config: {ignore: [src]}
`,
	} {
		t.Run(name, func(t *testing.T) {
			dev := startDev(t, map[string]string{
				"app/src/main.txt": "zero",
				"app/rpm.yml":      "name: app\ntargets:" + targets,
			})
			dev.waitForReload("app/src/main.txt", "starts")

			for _, content := range []string{"one", "two", "three", "four", "five"} {
				dev.write("app/src/main.txt", content)
				require.Eventually(t, func() bool { return dev.read("building") == content }, 5*time.Second, 5*time.Millisecond, content)
			}

			assert.Eventually(t, func() bool { return dev.read("running") == "five" }, 5*time.Second, 10*time.Millisecond)
		})
	}
}

func TestIntegration_DevBuildsNewFileEditedDuringNextBuild(t *testing.T) {
	shouldSkip(t)
	dev := startDev(t, map[string]string{
		"app/src/main.txt": "main",
		"app/rpm.yml": `name: app
targets:
  - name: app_build
    in: [src]
    cmd: cat src/* > ../building; sleep 0.4; cp ../building ../built
  - name: app_dev
    cmd: cat ../built > ../running; echo >> ../starts; exec sleep 60
`,
	})
	dev.waitForReload("app/src/main.txt", "starts")

	dev.write("app/src/main.txt", "edited ")
	require.Eventually(t, func() bool { return dev.read("building") == "edited " }, 5*time.Second, 5*time.Millisecond)
	dev.write("app/src/new.txt", "one")
	require.Eventually(t, func() bool { return dev.read("building") == "edited one" }, 5*time.Second, 5*time.Millisecond)
	dev.write("app/src/new.txt", "two")

	assert.Eventually(t, func() bool { return dev.read("running") == "edited two" }, 5*time.Second, 10*time.Millisecond)
}

func TestIntegration_DevRestartsGracefullyAndOnlyForWatchedFiles(t *testing.T) {
	shouldSkip(t)
	dev := startDev(t, map[string]string{
		"app/rpm.yml": `name: app
targets:
  - name: app_dev
    cmd: "trap 'sleep 0.2; echo >> ../cleaned; exit 0' TERM; echo >> ../starts; while :; do sleep 0.05; done"
    config: {ignore: ['*.log']}
`,
	})
	dev.waitForReload("app/main.txt", "starts")
	starts := dev.lines("starts")
	assert.Equal(t, starts-1, dev.lines("cleaned"))

	dev.write("app/output.log", "ignored")

	assert.Never(t, func() bool { return dev.lines("starts") != starts }, 500*time.Millisecond, 10*time.Millisecond)
	require.NoError(t, dev.stop())
	assert.Equal(t, starts, dev.lines("cleaned"))
	assert.NotContains(t, dev.log(), "exited")
}

func TestIntegration_DevReloadTimeoutIsConfigurable(t *testing.T) {
	shouldSkip(t)
	dev := startDev(t, map[string]string{
		"repo.yml": "project:\n  name: dev-reload\nstop:\n  reload: 10s\n",
		"app/rpm.yml": `name: app
targets:
  - name: app_dev
    cmd: "trap 'sleep 1.5; echo >> ../cleaned; exit 0' TERM; echo >> ../starts; while :; do sleep 0.05; done"
`,
	})

	dev.waitForReload("app/main.txt", "starts")

	assert.Equal(t, dev.lines("starts")-1, dev.lines("cleaned"))
}

func TestIntegration_DevDoesNotWaitForServerThatIgnoresTermination(t *testing.T) {
	shouldSkip(t)
	dev := startDev(t, map[string]string{
		"repo.yml": "project:\n  name: dev-reload\nstop:\n  timeout: 1s\n  reload: 1s\n",
		"app/rpm.yml": `name: app
targets:
  - name: app_dev
    cmd: "trap '' TERM; echo >> ../starts; while :; do sleep 0.05; done"
`,
	})
	dev.waitForReload("app/warmup.txt", "starts")
	starts := dev.lines("starts")

	dev.write("app/main.txt", "changed")

	require.Eventually(t, func() bool { return dev.lines("starts") > starts }, 5*time.Second, 10*time.Millisecond)
	stopped := time.Now()
	require.NoError(t, dev.stop())
	assert.Less(t, time.Since(stopped), 5*time.Second)
}

func TestIntegration_DevReportsExitedServerAndKeepsWatching(t *testing.T) {
	shouldSkip(t)
	dev := startDev(t, map[string]string{
		"app/status": "3",
		"app/rpm.yml": `name: app
targets:
  - name: app_dev
    cmd: if test -s status; then exit $(cat status); fi; echo >> ../starts; exec sleep 60
`,
	})
	require.Eventually(t, func() bool {
		return strings.Contains(dev.log(), `"level":"error","target":"app:app_dev","error":"exit status 3"`)
	}, 5*time.Second, 10*time.Millisecond)

	dev.saveUntil("app/status", "0", func() bool { return strings.Count(dev.log(), "exited") == 2 })
	dev.saveUntil("app/status", "", func() bool { return dev.lines("starts") == 1 })

	require.NoError(t, dev.stop())
	assert.Equal(t, 2, strings.Count(dev.log(), "exited"))
	assert.Equal(t, 1, strings.Count(dev.log(), `"level":"error"`))
}

func TestIntegration_DevReportsExitedServerWhileItsWorkerRuns(t *testing.T) {
	shouldSkip(t)
	dev := startDev(t, map[string]string{
		"app/status": "3",
		"app/rpm.yml": `name: app
targets:
  - name: app_dev
    cmd: if test -s status; then sleep 60 & echo $! > ../child.pid; exit $(cat status); fi; echo >> ../starts; exec sleep 60
`,
	})
	worker := childPID(t, dev.repoRoot)
	require.Eventually(t, func() bool {
		return strings.Contains(dev.log(), `"level":"error","target":"app:app_dev","error":"exit status 3"`)
	}, 5*time.Second, 10*time.Millisecond)
	require.NoError(t, syscall.Kill(worker, 0))

	dev.saveUntil("app/status", "", func() bool { return dev.lines("starts") == 1 })

	assertProcessExits(t, worker)
	require.NoError(t, dev.stop())
	assert.Equal(t, 1, strings.Count(dev.log(), "exited"))
}

func TestIntegration_DevIgnoresItsOwnLogFiles(t *testing.T) {
	shouldSkip(t)
	for _, out := range []string{"log/rpm/dev", "."} {
		t.Run(out, func(t *testing.T) {
			dev := startDev(t, map[string]string{
				"repo.yml": "project:\n  name: dev-reload\nlogs:\n  enabled: true\n  dev:\n    out: " + out + "\n",
				"rpm.yml": `name: app
targets:
  - name: app_dev
    cmd: echo >> starts; exec sleep 60
    config: {ignore: [starts]}
`,
			})
			dev.waitForReload("warmup.txt", "starts")
			starts := dev.lines("starts")

			assert.Never(t, func() bool { return dev.lines("starts") != starts }, 500*time.Millisecond, 10*time.Millisecond)
		})
	}
}

func TestIntegration_EnvironmentWatcherIgnoresLogFiles(t *testing.T) {
	shouldSkip(t)
	t.Parallel()
	watch := watchBundle(t, t.TempDir(), "app", "'//log'", "", time.Millisecond, "log/rpm/env/dev/notes.txt")

	watch.write("log/rpm/env/dev/1766000000000.txt")
	assert.Empty(t, watch.changes())
	watch.write("log/rpm/env/dev/notes.txt")
	assert.NotEmpty(t, watch.changes())
}

type devSession struct {
	t        *testing.T
	repoRoot string
	stop     func() error
}

func startDev(t *testing.T, files map[string]string) *devSession {
	t.Helper()
	repoRoot := t.TempDir()
	writeRepoFiles(t, repoRoot, map[string]string{"repo.yml": "project:\n  name: dev-reload\nlogs:\n  enabled: true\n"})
	writeRepoFiles(t, repoRoot, files)
	ctx, cancel := context.WithCancel(context.Background())
	result := make(chan error, 1)
	go func() { result <- runDev(ctx, repoRoot) }()
	dev := &devSession{t: t, repoRoot: repoRoot}
	stopped := false
	dev.stop = func() error {
		stopped = true
		cancel()
		return <-result
	}
	t.Cleanup(func() {
		if !stopped {
			assert.NoError(t, dev.stop())
		}
	})
	return dev
}

func (d *devSession) waitForReload(file string, servers ...string) {
	d.t.Helper()
	started := func(count int) func() bool {
		return func() bool {
			return !slices.ContainsFunc(servers, func(server string) bool { return d.lines(server) < count })
		}
	}
	require.Eventually(d.t, started(1), 5*time.Second, 10*time.Millisecond)
	d.saveUntil(file, "changed", started(2))
}

func (d *devSession) saveUntil(file, content string, done func() bool) {
	d.t.Helper()
	for range 5 {
		d.write(file, content)
		for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
			if done() {
				return
			}
		}
	}
	require.Fail(d.t, "change had no effect", file)
}

func (d *devSession) write(path, content string) {
	writeRepoFiles(d.t, d.repoRoot, map[string]string{path: content})
}

func (d *devSession) read(path string) string {
	data, _ := os.ReadFile(filepath.Join(d.repoRoot, path))
	return string(data)
}

func (d *devSession) lines(path string) int {
	return strings.Count(d.read(path), "\n")
}

func (d *devSession) log() string {
	entries, _ := os.ReadDir(filepath.Join(d.repoRoot, "log", "rpm", "dev"))
	var log strings.Builder
	for _, entry := range entries {
		log.WriteString(d.read(filepath.Join("log", "rpm", "dev", entry.Name())))
	}
	return log.String()
}
