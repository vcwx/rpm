package integration

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/vcwx/rpm/git"
)

func TestIntegration_ChangedFilesInsideLargerGitRepository(t *testing.T) {
	t.Parallel()
	gitRoot := t.TempDir()
	repoRoot := filepath.Join(gitRoot, "platform")
	run := func(args ...string) {
		command := exec.Command("git", args...)
		command.Dir = gitRoot
		output, err := command.CombinedOutput()
		require.NoError(t, err, string(output))
	}
	write := func(path string, content string) {
		path = filepath.Join(gitRoot, path)
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0755))
		require.NoError(t, os.WriteFile(path, []byte(content), 0644))
	}
	run("init", "-q")
	for _, path := range []string{"outside.txt", "platform/unchanged.txt", "platform/edited.txt", "platform/staged.txt", "platform/größe.txt", "platform/api/moved.txt"} {
		write(path, path+" one")
	}
	run("add", "-A")
	run("-c", "user.name=rpm", "-c", "user.email=rpm@example.invalid", "commit", "-q", "-m", "initial")
	write("outside.txt", "two")
	write("platform/edited.txt", "two")
	write("platform/größe.txt", "two")
	write("platform/new file.txt", "one")
	write("platform/staged.txt", "two")
	run("add", "platform/staged.txt")
	run("mv", "platform/api/moved.txt", "platform/moved.txt")

	changed, err := git.GetChangedFiles(repoRoot)

	require.NoError(t, err)
	expected := []string{"api/moved.txt", "edited.txt", "größe.txt", "moved.txt", "new file.txt", "staged.txt"}
	for i, path := range expected {
		expected[i] = filepath.Join(repoRoot, path)
	}
	assert.ElementsMatch(t, expected, changed)
}

func TestIntegration_ChangedFilesOutsideGitRepositoryFails(t *testing.T) {
	t.Parallel()

	_, err := git.GetChangedFiles(t.TempDir())

	require.ErrorContains(t, err, "not a git repository")
}

func TestIntegration_ChangedFilesInsideSubmodules(t *testing.T) {
	shouldSkip(t)
	t.Parallel()
	workspace := t.TempDir()
	repoRoot := filepath.Join(workspace, "repo")
	library := filepath.Join(repoRoot, "libs", "library")
	nested := filepath.Join(library, "nested")
	commit := func(dir string, message string) {
		runGit(t, dir, "add", "-A")
		runGit(t, dir, "-c", "user.name=rpm", "-c", "user.email=rpm@example.invalid", "commit", "-q", "-m", message)
	}
	addSubmodule := func(dir string, source string, path string) {
		runGit(t, dir, "-c", "protocol.file.allow=always", "submodule", "--quiet", "add", filepath.Join(workspace, source), path)
	}
	for _, name := range []string{"nested", "library", "unused", "repo"} {
		writeRepoFile(t, workspace, name+"/unchanged.txt", "one")
		writeRepoFile(t, workspace, name+"/edited.txt", "one")
		writeRepoFile(t, workspace, name+"/committed.txt", "one")
		runGit(t, filepath.Join(workspace, name), "init", "-q")
		commit(filepath.Join(workspace, name), "initial")
	}
	addSubmodule(filepath.Join(workspace, "library"), "nested", "nested")
	commit(filepath.Join(workspace, "library"), "nested")
	addSubmodule(repoRoot, "library", "libs/library")
	addSubmodule(repoRoot, "unused", "libs/unused")
	commit(repoRoot, "submodules")
	runGit(t, repoRoot, "submodule", "--quiet", "deinit", "-f", "libs/unused")
	runGit(t, library, "-c", "protocol.file.allow=always", "submodule", "--quiet", "update", "--init")
	changedFiles := func() []string {
		changed, err := git.GetChangedFiles(repoRoot)
		require.NoError(t, err)
		files := []string{}
		for _, path := range changed {
			if info, err := os.Stat(path); err != nil || !info.IsDir() {
				file, err := filepath.Rel(repoRoot, path)
				require.NoError(t, err)
				files = append(files, file)
			}
		}
		return files
	}
	require.Empty(t, changedFiles())

	writeRepoFile(t, nested, "committed.txt", "two")
	commit(nested, "change")
	writeRepoFile(t, library, "committed.txt", "two")
	commit(library, "change")
	for _, dir := range []string{nested, library} {
		writeRepoFile(t, dir, "edited.txt", "two")
		writeRepoFile(t, dir, "new.txt", "one")
	}

	assert.ElementsMatch(t, []string{
		"libs/library/committed.txt", "libs/library/edited.txt", "libs/library/new.txt",
		"libs/library/nested/committed.txt", "libs/library/nested/edited.txt", "libs/library/nested/new.txt",
	}, changedFiles())
}
