package integration

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vcwx/rpm/actions"
	"github.com/vcwx/rpm/config"
	"github.com/vcwx/rpm/dag"
	"github.com/vcwx/rpm/logger"
	"github.com/vcwx/rpm/models"
	"github.com/vcwx/rpm/stores/builds"
)

func TestIntegration_BuildCacheReportsSkippedOnSecondRun(t *testing.T) {
	shouldSkip(t)

	repoRoot := loadFixtureRepo(t, "build-cache")

	targetID := "app:artifact_build"

	firstResult := runBuild(t, repoRoot, targetID)
	assert.Equal(t, []string{targetID}, firstResult.Executed, "first run must execute the target")
	assert.Empty(t, firstResult.Skipped)
	assert.Empty(t, firstResult.Failed)

	secondResult := runBuild(t, repoRoot, targetID)
	assert.Equal(t, []string{targetID}, secondResult.Skipped, "second run must report the cached target as skipped")
	assert.Empty(t, secondResult.Executed)
	assert.Empty(t, secondResult.Failed)
}

func TestIntegration_BuildRunsAgainAfterFailureOverwroteOutput(t *testing.T) {
	shouldSkip(t)

	const targetID = "app:artifact_build"
	tests := []struct {
		name        string
		brokenInput string
		force       bool
	}{
		{name: "failure after a reverted edit", brokenInput: "edited"},
		{name: "failure of a forced build", brokenInput: "original", force: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repoRoot := t.TempDir()
			writeRepoFiles(t, repoRoot, map[string]string{
				"repo.yml": "project:\n  name: failures\n",
				"app/rpm.yml": `name: app
targets:
  - name: artifact_build
    in: ['in.txt']
    out: ['out.txt']
    cmd: 'echo partial > out.txt && test ! -e fail && cp in.txt out.txt'
`,
				"app/in.txt": "original",
			})
			assert.Equal(t, []string{targetID}, runBuild(t, repoRoot, targetID).Executed)

			writeRepoFiles(t, repoRoot, map[string]string{"app/in.txt": tt.brokenInput, "app/fail": ""})
			assert.Len(t, runBuildWith(t, context.Background(), repoRoot, 1, tt.force, targetID).Failed, 1)
			writeRepoFiles(t, repoRoot, map[string]string{"app/in.txt": "original"})
			require.NoError(t, os.Remove(filepath.Join(repoRoot, "app/fail")))

			assert.Equal(t, []string{targetID}, runBuild(t, repoRoot, targetID).Executed)
			assert.Equal(t, "original", readFile(t, filepath.Join(repoRoot, "app/out.txt")))
		})
	}
}

func TestIntegration_InterruptedBuildIsNotCached(t *testing.T) {
	shouldSkip(t)

	const targetID = "app:artifact_build"
	repoRoot := t.TempDir()
	writeRepoFiles(t, repoRoot, map[string]string{
		"repo.yml": "project:\n  name: interruptions\n",
		"app/rpm.yml": `name: app
targets:
  - name: artifact_build
    in: ['in.txt']
    cmd: 'trap "exit 0" TERM; test ! -e hang || { touch started; while :; do sleep 0.02; done; }'
`,
		"app/in.txt": "original",
	})
	assert.Equal(t, []string{targetID}, runBuild(t, repoRoot, targetID).Executed)
	writeRepoFiles(t, repoRoot, map[string]string{"app/hang": ""})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	results := make(chan *models.Result, 1)
	go func() {
		defer close(results)
		results <- runBuildWith(t, ctx, repoRoot, 1, true, targetID)
	}()
	require.Eventually(t, func() bool {
		_, err := os.Stat(filepath.Join(repoRoot, "app/started"))
		return err == nil
	}, 10*time.Second, 10*time.Millisecond)
	assert.NotContains(t, readBuildCache(t, repoRoot), targetID, "a killed process must not leave an entry behind")
	cancel()
	result := <-results
	require.NotNil(t, result)
	assert.Len(t, result.Failed, 1)
	require.NoError(t, os.Remove(filepath.Join(repoRoot, "app/hang")))

	assert.Equal(t, []string{targetID}, runBuild(t, repoRoot, targetID).Executed)
	assert.Equal(t, []string{targetID}, runBuild(t, repoRoot, targetID).Skipped)
}

func writeRepoFiles(t *testing.T, repoRoot string, files map[string]string) {
	t.Helper()
	for path, content := range files {
		writeRepoFile(t, repoRoot, path, content)
	}
}

func readBuildCache(t *testing.T, repoRoot string) string {
	t.Helper()
	return readFile(t, filepath.Join(repoRoot, ".rpm", "cache", "builds.json"))
}

func runBuild(t *testing.T, repoRoot, targetID string) *models.Result {
	t.Helper()
	return runBuildWith(t, context.Background(), repoRoot, 1, false, targetID)
}

func runBuildWith(t *testing.T, ctx context.Context, repoRoot string, parallel int, force bool, targetIDs ...string) *models.Result {
	t.Helper()

	cfg := config.NewConfigWithRepoFile(filepath.Join(repoRoot, "repo.yml"))

	graph := dag.NewGraph()
	for _, bundle := range cfg.Bundles() {
		for _, target := range bundle.Targets {
			graph.AddTarget(target)
		}
	}
	require.NoError(t, graph.Resolve(cfg.Bundles()))

	store := builds.NewStore(cfg.BuildsPath())
	require.NoError(t, store.Load())

	log := logger.New(logger.ErrorLevel)
	action := actions.NewBuildAction(cfg, graph, store, log, parallel, force)

	result, err := action.Execute(ctx, targetIDs)
	require.NoError(t, err)
	return result
}
