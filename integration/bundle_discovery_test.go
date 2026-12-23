package integration

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	rootconfig "github.com/vcwx/rpm/config"
)

func TestIntegration_BundleDiscoverySkipsUntrackedDirectories(t *testing.T) {
	t.Parallel()
	repoRoot := t.TempDir()
	writeRepoFile(t, repoRoot, "repo.yml", "project:\n  name: discovery\n")
	writeRepoFile(t, repoRoot, "apps/tracked/main.go", "package main\n")
	writeRepoFile(t, repoRoot, "libs/deep/nested/rpm.yml", "name: nested\n")
	gitInitRepo(t, repoRoot)
	writeRepoFile(t, repoRoot, "apps/tracked/rpm.yml", "name: tracked\n")
	writeRepoFile(t, repoRoot, "apps/untracked/rpm.yml", "name: untracked\n")

	repo := rootconfig.NewConfigWithRepoFile(filepath.Join(repoRoot, "repo.yml"))

	assert.Contains(t, repo.Bundles(), "tracked")
	assert.Contains(t, repo.Bundles(), "nested")
	assert.NotContains(t, repo.Bundles(), "untracked")
}

func TestIntegration_BundleDiscoveryReadsSubmoduleBundles(t *testing.T) {
	t.Parallel()
	library := t.TempDir()
	writeRepoFile(t, library, "tools/rpm.yml", "name: submodule\n")
	gitInitRepo(t, library)
	runGit(t, library, "-c", "user.name=Test", "-c", "user.email=test@example.com", "commit", "--quiet", "-m", "init")
	repoRoot := t.TempDir()
	writeRepoFile(t, repoRoot, "repo.yml", "project:\n  name: discovery\n")
	gitInitRepo(t, repoRoot)
	runGit(t, repoRoot, "-c", "protocol.file.allow=always", "submodule", "--quiet", "add", library, "vendor/library")

	repo := rootconfig.NewConfigWithRepoFile(filepath.Join(repoRoot, "repo.yml"))

	assert.Contains(t, repo.Bundles(), "submodule")
}

func runGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	output, err := cmd.CombinedOutput()
	require.NoError(t, err, string(output))
}

func writeRepoFile(t *testing.T, root string, path string, content string) {
	t.Helper()
	path = filepath.Join(root, path)
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0755))
	require.NoError(t, os.WriteFile(path, []byte(content), 0644))
}
