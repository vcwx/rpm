package exec

import (
	"bufio"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/vcwx/rpm/config"
	"github.com/vcwx/rpm/models"
	"github.com/vcwx/rpm/pathsafe"
)

const (
	DependencyEnvBegin = "# >>> rpm dependency env (managed by `rpm env up`) >>>"
	DependencyEnvEnd   = "# <<< rpm dependency env <<<"
)

func ComposeEnv(repoRoot string, repo *config.RepoConfig, bundle *models.Bundle, target *models.Target) []string {
	roots := map[string]string{"REPO_ROOT": repoRoot, "BUNDLE_ROOT": filepath.Join(repoRoot, bundle.Path)}
	return ProcessEnv(targetEnv(repoRoot, repo, bundle, target, roots, true))
}

func ConfiguredEnv(repoRoot string, repo *config.RepoConfig, bundle *models.Bundle, target *models.Target) map[string]string {
	return targetEnv(repoRoot, repo, bundle, target, nil, false)
}

func targetEnv(repoRoot string, repo *config.RepoConfig, bundle *models.Bundle, target *models.Target, roots map[string]string, withDependencyEnv bool) map[string]string {
	env := make(map[string]string)
	maps.Copy(env, repo.Env.Vars)
	maps.Copy(env, roots)
	maps.Copy(env, bundle.Env)
	maps.Copy(env, target.Env)
	maps.Copy(env, loadTargetDotenv(filepath.Join(repoRoot, bundle.Path), target, withDependencyEnv))
	return env
}

func loadTargetDotenv(bundleRoot string, target *models.Target, withDependencyEnv bool) map[string]string {
	vars := make(map[string]string)
	if !target.Config.Dotenv.Enabled {
		return vars
	}

	if dotenvVars, err := loadDotenv(filepath.Join(bundleRoot, ".env"), withDependencyEnv); err == nil {
		maps.Copy(vars, dotenvVars)
	}

	for _, file := range target.Config.Dotenv.Files {
		pattern, err := pathsafe.Resolve(bundleRoot, file)
		if err != nil {
			continue
		}
		matches, err := filepath.Glob(pattern)
		if err != nil || len(matches) == 0 {
			matches = []string{pattern}
		}
		for _, filePath := range matches {
			if fileVars, err := loadDotenv(filePath, withDependencyEnv); err == nil {
				maps.Copy(vars, fileVars)
			}
		}
	}

	return vars
}

func LoadDotenv(path string) (map[string]string, error) {
	return loadDotenv(path, true)
}

func loadDotenv(path string, withDependencyEnv bool) (map[string]string, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = file.Close() }()

	result := make(map[string]string)
	scanner := bufio.NewScanner(file)
	inDependencyEnv := false

	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == DependencyEnvBegin || line == DependencyEnvEnd {
			inDependencyEnv = line == DependencyEnvBegin
		}

		if line == "" || strings.HasPrefix(line, "#") || inDependencyEnv && !withDependencyEnv {
			continue
		}

		idx := strings.Index(line, "=")
		if idx == -1 {
			continue
		}

		key := strings.TrimSpace(line[:idx])
		value := strings.TrimSpace(line[idx+1:])

		if len(value) >= 2 {
			if (value[0] == '"' && value[len(value)-1] == '"') ||
				(value[0] == '\'' && value[len(value)-1] == '\'') {
				value = value[1 : len(value)-1]
			}
		}

		result[key] = value
	}

	return result, scanner.Err()
}

func ProcessEnv(values map[string]string) []string {
	return MergeEnv(os.Environ(), envList(values))
}

func MergeEnv(base, override []string) []string {
	merged := make(map[string]string)
	for _, item := range slices.Concat(base, override) {
		if key, value, ok := strings.Cut(item, "="); ok {
			merged[key] = value
		}
	}
	return envList(merged)
}

func envList(values map[string]string) []string {
	env := make([]string, 0, len(values))
	for _, key := range slices.Sorted(maps.Keys(values)) {
		env = append(env, key+"="+values[key])
	}
	return env
}
