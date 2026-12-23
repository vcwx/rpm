package git

import (
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/pkg/errors"
)

const submoduleMode = "160000 "

var repositoryVariables = []string{"GIT_DIR", "GIT_WORK_TREE", "GIT_INDEX_FILE", "GIT_PREFIX", "GIT_OBJECT_DIRECTORY", "GIT_COMMON_DIR"}

func TrackedDirs(repoRoot string) (func(dir string) bool, error) {
	cmd := exec.Command("git", "ls-files", "-z", "--recurse-submodules")
	cmd.Dir = repoRoot
	output, err := cmd.Output()
	if err != nil {
		var exitError *exec.ExitError
		if errors.As(err, &exitError) {
			// assume tracked when not in a git repo
			return func(string) bool { return true }, nil
		}
		return nil, err
	}

	dirs := make(map[string]bool)
	for _, file := range strings.Split(strings.TrimSuffix(string(output), "\x00"), "\x00") {
		if file == "" {
			continue
		}
		for dir := path.Dir(file); !dirs[dir]; dir = path.Dir(dir) {
			dirs[dir] = true
		}
	}
	return func(dir string) bool { return dirs[filepath.ToSlash(dir)] }, nil
}

func GetChangedFiles(repoRoot string) ([]string, error) {
	return changedSince(repoRoot, "HEAD", nil)
}

func changedSince(repoRoot, base string, env []string) ([]string, error) {
	untracked, err := list(repoRoot, env, "ls-files", "-z", "--others", "--exclude-standard")
	if err != nil {
		return nil, err
	}
	changed, err := list(repoRoot, env, "diff", "-z", "--name-only", "--relative", "--no-renames", base)
	if err != nil {
		return nil, err
	}
	files := absolute(repoRoot, append(changed, untracked...))

	entries, err := list(repoRoot, env, "ls-files", "-z", "--stage")
	if err != nil {
		return nil, err
	}
	for _, entry := range entries {
		_, submodule, _ := strings.Cut(entry, "\t")
		if !strings.HasPrefix(entry, submoduleMode) {
			continue
		}
		inSubmodule, err := changedInSubmodule(repoRoot, base, submodule, env)
		if err != nil {
			return nil, err
		}
		files = append(files, inSubmodule...)
	}
	return files, nil
}

func changedInSubmodule(repoRoot, base, submodule string, env []string) ([]string, error) {
	root := filepath.Join(repoRoot, submodule)
	if _, err := os.Stat(filepath.Join(root, ".git")); err != nil {
		return nil, nil
	}

	submoduleEnv := withoutRepository(os.Environ())
	recorded, err := list(repoRoot, env, "rev-parse", "--verify", "-q", base+":./"+submodule)
	if err == nil {
		commit := strings.TrimSpace(recorded[0])
		if _, err := list(root, submoduleEnv, "cat-file", "-e", commit+"^{commit}"); err == nil {
			return changedSince(root, commit, submoduleEnv)
		}
	}

	emptyTree, err := list(root, submoduleEnv, "hash-object", "-t", "tree", "--stdin")
	if err != nil {
		return nil, err
	}
	return changedSince(root, strings.TrimSpace(emptyTree[0]), submoduleEnv)
}

func withoutRepository(env []string) []string {
	return slices.DeleteFunc(env, func(variable string) bool {
		name, _, _ := strings.Cut(variable, "=")
		return slices.Contains(repositoryVariables, name)
	})
}

func absolute(root string, files []string) []string {
	paths := make([]string, 0, len(files))
	for _, file := range files {
		paths = append(paths, filepath.Join(root, file))
	}
	return paths
}

func list(dir string, env []string, args ...string) ([]string, error) {
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = env
	output, err := cmd.Output()
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			return nil, errors.Wrapf(err, "git %s: %s", args[0], strings.TrimSpace(string(exitErr.Stderr)))
		}
		return nil, errors.Wrapf(err, "git %s", args[0])
	}
	return slices.DeleteFunc(strings.Split(string(output), "\x00"), func(line string) bool { return line == "" }), nil
}
