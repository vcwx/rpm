package integration

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vcwx/rpm/models"
)

func TestIntegration_BuildRebuildsDependentsOfRebuiltLocalDependency(t *testing.T) {
	repoRoot := t.TempDir()
	write := func(path string, content string) {
		path = filepath.Join(repoRoot, path)
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0755))
		require.NoError(t, os.WriteFile(path, []byte(content), 0644))
	}
	write("repo.yml", "project:\n  name: rebuilds\n")
	write("app/rpm.yml", `name: app
targets:
  - name: assets_build
    in: ['assets.txt']
    cmd: 'true'
  - name: bundle_build
    in: ['bundle.txt']
    deps: [':assets_build']
    cmd: 'true'
`)
	write("app/assets.txt", "one")
	write("app/bundle.txt", "one")
	targets := []string{"app:assets_build", "app:bundle_build"}
	assert.ElementsMatch(t, targets, runBuild(t, repoRoot, "app:bundle_build").Executed)
	assert.ElementsMatch(t, targets, runBuild(t, repoRoot, "app:bundle_build").Skipped)

	write("app/assets.txt", "two")

	assert.ElementsMatch(t, targets, runBuild(t, repoRoot, "app:bundle_build").Executed)
}

func TestIntegration_BuildRebuildsDependentsAfterEarlierRun(t *testing.T) {
	shouldSkip(t)

	const lib, middle, app = "lib:assets_build", "lib:prepare", "app:bundle_build"
	setup := func(t *testing.T) string {
		repoRoot := t.TempDir()
		writeRepoFiles(t, repoRoot, map[string]string{
			"repo.yml": "project:\n  name: earlier-runs\n",
			"lib/rpm.yml": `name: lib
targets:
  - name: assets_build
    in: ['assets.txt']
    cmd: 'true'
  - name: prepare
    deps: [':assets_build']
    cmd: 'true'
`,
			"app/rpm.yml": `name: app
targets:
  - name: bundle_build
    deps: ['lib:prepare']
    cmd: 'test ! -e fail'
`,
			"lib/assets.txt": "one",
		})
		assert.ElementsMatch(t, []string{lib, middle, app}, runBuild(t, repoRoot, app).Executed)
		assert.ElementsMatch(t, []string{lib, middle, app}, runBuild(t, repoRoot, app).Skipped)
		writeRepoFiles(t, repoRoot, map[string]string{"lib/assets.txt": "two"})
		return repoRoot
	}

	t.Run("dependencies built alone", func(t *testing.T) {
		repoRoot := setup(t)
		assert.ElementsMatch(t, []string{lib, middle}, runBuild(t, repoRoot, middle).Executed)

		result := runBuild(t, repoRoot, app)
		assert.Equal(t, []string{app}, result.Executed)
		assert.ElementsMatch(t, []string{lib, middle}, result.Skipped)
		assert.ElementsMatch(t, []string{lib, middle, app}, runBuild(t, repoRoot, app).Skipped)
	})

	t.Run("dependent failed", func(t *testing.T) {
		repoRoot := setup(t)
		writeRepoFiles(t, repoRoot, map[string]string{"app/fail": ""})
		result := runBuild(t, repoRoot, app)
		assert.ElementsMatch(t, []string{lib, middle}, result.Executed)
		assert.Len(t, result.Failed, 1)
		require.NoError(t, os.Remove(filepath.Join(repoRoot, "app/fail")))

		assert.Equal(t, []string{app}, runBuild(t, repoRoot, app).Executed)
	})
}

func TestIntegration_ParallelBuildTracksSharedDependencies(t *testing.T) {
	shouldSkip(t)

	repoRoot := t.TempDir()
	side := func(name string, value string) string {
		return "name: " + name + `
targets:
  - name: value_build
    deps: ['base:base_build']
    cmd: 'echo ` + value + ` > value.txt'
`
	}
	writeRepoFiles(t, repoRoot, map[string]string{
		"repo.yml":      "project:\n  name: diamond\n",
		"base/rpm.yml":  "name: base\ntargets:\n  - name: base_build\n    in: ['base.txt']\n    cmd: 'true'\n",
		"base/base.txt": "one",
		"left/rpm.yml":  side("left", "one"),
		"right/rpm.yml": side("right", "two"),
		"top/rpm.yml":   "name: top\ntargets:\n  - name: top_build\n    deps: ['left:value_build', 'right:value_build']\n    cmd: 'true'\n",
	})
	const base, left, right, top = "base:base_build", "left:value_build", "right:value_build", "top:top_build"
	build := func(targetIDs ...string) *models.Result {
		return runBuildWith(t, context.Background(), repoRoot, 8, false, targetIDs...)
	}
	assert.ElementsMatch(t, []string{base, left, right, top}, build(top).Executed)
	assert.ElementsMatch(t, []string{base, left, right, top}, build(top).Skipped)

	writeRepoFiles(t, repoRoot, map[string]string{"base/base.txt": "two"})
	assert.Equal(t, []string{base}, build(base).Executed)
	assert.ElementsMatch(t, []string{left, right, top}, build(top).Executed)

	writeRepoFiles(t, repoRoot, map[string]string{
		"left/rpm.yml":  side("left", "two"),
		"right/rpm.yml": side("right", "one"),
	})
	assert.ElementsMatch(t, []string{left, right}, build(left, right).Executed)
	assert.Equal(t, []string{top}, build(top).Executed, "dependencies that swap their results must still rebuild the dependent")
}
