package builds

import (
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/vcwx/rpm/cache/hashing"
	"github.com/vcwx/rpm/glob"
	"github.com/vcwx/rpm/models"
)

type Validator struct {
	repoRoot    string
	shell       string
	toolVersion string
	store       *Store
}

func NewValidator(repoRoot, shell, toolVersion string, store *Store) *Validator {
	return &Validator{
		repoRoot:    repoRoot,
		shell:       shell,
		toolVersion: toolVersion,
		store:       store,
	}
}

func (v *Validator) ShouldBuild(target *models.Target, env map[string]string, dependencyHashes ...string) (bool, string, error) {
	bundleRoot := filepath.Join(v.repoRoot, target.BundlePath)

	filesHash, err := hashing.HashInputs(v.repoRoot, bundleRoot, target.In, target.Out...)
	if err != nil {
		return true, filesHash, err
	}

	currentHash := v.compositeHash(target, env, dependencyHashes, filesHash)

	entry, ok := v.store.Get(target.ID())
	if !ok {
		return true, currentHash, nil
	}

	if entry.InputHash != currentHash {
		return true, currentHash, nil
	}

	if !v.outputsExist(target) {
		return true, currentHash, nil
	}

	return false, currentHash, nil
}

func (v *Validator) compositeHash(target *models.Target, env map[string]string, dependencyHashes []string, filesHash string) string {
	return hashing.CombineHash(
		filesHash,
		target.Cmd,
		v.shell,
		v.toolVersion,
		target.Config.WorkingDir,
		joinSortedEnv(env),
		joinSortedEnv(target.Env),
		joinSorted(target.Deps),
		joinSorted(dependencyHashes),
		joinSorted(target.Out),
	)
}

func joinSortedEnv(env map[string]string) string {
	pairs := make([]string, 0, len(env))
	for name, value := range env {
		pairs = append(pairs, name+"="+value)
	}
	sort.Strings(pairs)
	return strings.Join(pairs, "\n")
}

func joinSorted(values []string) string {
	sorted := append([]string(nil), values...)
	sort.Strings(sorted)
	return strings.Join(sorted, "\n")
}

func (v *Validator) outputsExist(target *models.Target) bool {
	if len(target.Out) == 0 {
		return true
	}

	for _, out := range target.Out {
		pattern := v.resolveOutputPath(out, target.BundlePath)

		if !glob.Contained(v.repoRoot, pattern) {
			return false
		}

		if strings.Contains(out, "*") {
			matches, err := glob.Expand(pattern)
			if err != nil || len(matches) == 0 {
				return false
			}
			continue
		}

		if _, err := os.Stat(glob.Unescape(pattern)); os.IsNotExist(err) {
			return false
		}
	}

	return true
}

func (v *Validator) resolveOutputPath(out, bundlePath string) string {
	return glob.ResolveOutput(v.repoRoot, filepath.Join(v.repoRoot, bundlePath), out)
}
