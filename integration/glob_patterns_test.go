package integration

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/vcwx/rpm/config"
	"github.com/vcwx/rpm/dag"
)

func TestIntegration_InputPatternsSelectTheSameFilesForCacheAndAffected(t *testing.T) {
	tests := []struct {
		name    string
		pattern string
		file    string
		matches bool
	}{
		{name: "any depth", pattern: "src/**/*.go", file: "app/src/a/b/main.go", matches: true},
		{name: "zero directories", pattern: "src/**/*.go", file: "app/src/main.go", matches: true},
		{name: "wildcard before any depth", pattern: "packages/*/src/**", file: "app/packages/ui/src/a/button.ts", matches: true},
		{name: "any depth twice", pattern: "**/src/**/*.ts", file: "app/packages/ui/src/a/button.ts", matches: true},
		{name: "alternatives", pattern: "src/**/*.{ts,tsx}", file: "app/src/a/button.tsx", matches: true},
		{name: "current directory prefix", pattern: "./src/**/*.go", file: "app/src/a/main.go", matches: true},
		{name: "repository root", pattern: "//shared/**/*.go", file: "shared/a/main.go", matches: true},
		{name: "other extension", pattern: "src/**/*.go", file: "app/src/a/main.py", matches: false},
		{name: "other directory", pattern: "src/**/*.go", file: "app/lib/src/main.go", matches: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repoRoot := t.TempDir()
			write := func(path string, content string) {
				path = filepath.Join(repoRoot, path)
				require.NoError(t, os.MkdirAll(filepath.Dir(path), 0755))
				require.NoError(t, os.WriteFile(path, []byte(content), 0644))
			}
			write("repo.yml", "project:\n  name: globs\n")
			write("app/rpm.yml", "name: app\ntargets:\n  - name: app_build\n    in: ['"+tt.pattern+"']\n    cmd: 'true'\n")
			write(tt.file, "one")
			runBuild(t, repoRoot, "app:app_build")
			require.Equal(t, []string{"app:app_build"}, runBuild(t, repoRoot, "app:app_build").Skipped)

			write(tt.file, "two")

			graph := dag.NewGraph()
			cfg := config.NewConfigWithRepoFile(filepath.Join(repoRoot, "repo.yml"))
			target, ok := cfg.Bundles()["app"].Target("app_build")
			require.True(t, ok)
			graph.AddTarget(target)
			affected := dag.NewSelector(graph, repoRoot).SelectAffected([]string{filepath.Join(repoRoot, tt.file)})
			assert.Equal(t, tt.matches, len(affected) == 1, "affected")
			assert.Equal(t, tt.matches, len(runBuild(t, repoRoot, "app:app_build").Executed) == 1, "rebuilt")
		})
	}
}
