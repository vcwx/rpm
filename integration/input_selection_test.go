package integration

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/vcwx/rpm/config"
	"github.com/vcwx/rpm/dag"
)

func TestIntegration_InputsSelectTheSameFilesForCacheAndAffected(t *testing.T) {
	shouldSkip(t)
	tests := []struct {
		name    string
		repo    string
		in      string
		out     string
		file    string
		matches bool
	}{
		{name: "template braces", in: "'{{cookiecutter.slug}}/**'", file: "app/{{cookiecutter.slug}}/main.py", matches: true},
		{name: "braces around a name", in: "'tpl/{name}/t.txt'", file: "app/tpl/{name}/t.txt", matches: true},
		{name: "unclosed brace", in: "'tpl/{name/*.txt'", file: "app/tpl/{name/t.txt", matches: true},
		{name: "escaped braces", in: `'tpl/\{name\}/t.txt'`, file: "app/tpl/{name}/t.txt", matches: true},
		{name: "escaped alternatives", in: `'tpl/\{a,b\}.txt'`, file: "app/tpl/{a,b}.txt", matches: true},
		{name: "alternatives next to template braces", in: "'{{slug}}/*.{js,ts}'", file: "app/{{slug}}/main.ts", matches: true},
		{name: "alternatives with directories", in: "'{src,lib/api}/**'", file: "app/lib/api/main.ts", matches: true},

		{name: "class in repository path", repo: "p[wip]", in: "'src/**/*.go'", file: "app/src/main.go", matches: true},
		{name: "braces in repository path", repo: "p{x}", in: "'src/**/*.go'", file: "app/src/main.go", matches: true},
		{name: "alternatives in repository path", repo: "p{a,b}", in: "'//shared/*.go'", file: "shared/main.go", matches: true},
		{name: "wildcards in repository path", repo: "p*?", in: "go.sum", file: "app/go.sum", matches: true},
		{name: "backslash in repository path", repo: `p\x`, in: "'src/*.go'", file: "app/src/main.go", matches: true},

		{name: "folder", in: "src", file: "app/src/a/main.go", matches: true},
		{name: "folder below wildcard", in: "'packages/*/src'", file: "app/packages/ui/src/a/button.ts", matches: true},
		{name: "folder at any depth", in: "'**/src'", file: "app/packages/ui/src/a/button.ts", matches: true},
		{name: "folder alternatives", in: "'{src,lib}'", file: "app/lib/a/main.go", matches: true},
		{name: "bundle folder", in: "'.'", file: "app/main.go", matches: true},
		{name: "wildcard is not a folder", in: "'*'", file: "app/src/main.go", matches: false},
		{name: "wildcard in folder is not a folder", in: "'src/*'", file: "app/src/a/main.go", matches: false},
		{name: "dependencies in folder", in: "'.'", file: "app/node_modules/pkg/index.js", matches: false},
		{name: "dependencies found at any depth", in: "'**/src'", file: "app/node_modules/pkg/src/index.js", matches: false},
		{name: "outputs in folder", in: "'.'", out: "dist", file: "app/dist/a/main.js", matches: false},
		{name: "rooted outputs in folder", in: "'.'", out: "/build", file: "app/build/a/main.js", matches: false},
		{name: "output patterns in folder", in: "src", out: "'src/**/*.gen.go'", file: "app/src/a/main.gen.go", matches: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repoRoot := filepath.Join(t.TempDir(), tt.repo)
			write := func(path string, content string) {
				path = filepath.Join(repoRoot, path)
				require.NoError(t, os.MkdirAll(filepath.Dir(path), 0755))
				require.NoError(t, os.WriteFile(path, []byte(content), 0644))
			}
			affected := func() []*dag.Node {
				graph := dag.NewGraph()
				target, ok := config.NewConfigWithRepoFile(filepath.Join(repoRoot, "repo.yml")).Bundles()["app"].Target("app_build")
				require.True(t, ok)
				graph.AddTarget(target)
				return dag.NewSelector(graph, repoRoot).SelectAffected([]string{filepath.Join(repoRoot, tt.file)})
			}
			write("repo.yml", "project:\n  name: inputs\n")
			write("app/rpm.yml", "name: app\ntargets:\n  - name: app_build\n    in: ["+tt.in+"]\n    out: ["+tt.out+"]\n    cmd: 'true'\n")
			write(tt.file, "one")
			if strings.HasPrefix(tt.out, "'") {
				write("app/src/other.gen.go", "one")
			}
			runBuild(t, repoRoot, "app:app_build")
			require.Equal(t, []string{"app:app_build"}, runBuild(t, repoRoot, "app:app_build").Skipped)

			write(tt.file, "two")

			assert.Equal(t, tt.matches, len(affected()) == 1, "affected by edit")
			assert.Equal(t, tt.matches, len(runBuild(t, repoRoot, "app:app_build").Executed) == 1, "rebuilt after edit")
			require.NoError(t, os.RemoveAll(filepath.Dir(filepath.Join(repoRoot, tt.file))))
			if filepath.Dir(tt.file) != "app" {
				assert.Equal(t, tt.matches, len(affected()) == 1, "affected by removal")
			}
		})
	}
}

func TestIntegration_BuildIsCachedWhenOutputIsInsideInputFolder(t *testing.T) {
	shouldSkip(t)
	for _, bundle := range []string{".", "app", "[app]"} {
		t.Run(bundle, func(t *testing.T) {
			repoRoot := filepath.Join(t.TempDir(), "p[wip]{x}")
			require.NoError(t, os.MkdirAll(filepath.Join(repoRoot, bundle), 0755))
			require.NoError(t, os.WriteFile(filepath.Join(repoRoot, "repo.yml"), []byte("project:\n  name: outputs\n"), 0644))
			require.NoError(t, os.WriteFile(filepath.Join(repoRoot, bundle, "rpm.yml"), []byte(`name: app
targets:
  - name: app_build
    in: ['.']
    out: ['/build', './dist/*.js', '//bin/[slug].js']
    cmd: mkdir -p build dist "$REPO_ROOT/bin" && echo built | tee build/a dist/a.js "$REPO_ROOT/bin/[slug].js"
`), 0644))

			first := runBuild(t, repoRoot, "app:app_build")
			second := runBuild(t, repoRoot, "app:app_build")

			assert.Equal(t, []string{"app:app_build"}, first.Executed)
			assert.Equal(t, []string{"app:app_build"}, second.Skipped)
			require.NoError(t, os.Remove(filepath.Join(repoRoot, bundle, "dist", "a.js")))
			assert.Equal(t, []string{"app:app_build"}, runBuild(t, repoRoot, "app:app_build").Executed)
		})
	}
}

func TestIntegration_ChangedBundleConfigAffectsAllTargetsOfTheBundle(t *testing.T) {
	shouldSkip(t)
	repoRoot := t.TempDir()
	graph := dag.NewGraph()
	for _, bundle := range []string{"api", "web"} {
		require.NoError(t, os.MkdirAll(filepath.Join(repoRoot, bundle), 0755))
		require.NoError(t, os.WriteFile(filepath.Join(repoRoot, bundle, "rpm.yml"), []byte("name: "+bundle+"\ntargets:\n  - name: app_build\n    in: ['*.go']\n    cmd: 'true'\n  - name: app_test\n    cmd: 'true'\n"), 0644))
	}
	require.NoError(t, os.WriteFile(filepath.Join(repoRoot, "repo.yml"), []byte("project:\n  name: affected\n"), 0644))
	for _, bundle := range config.NewConfigWithRepoFile(filepath.Join(repoRoot, "repo.yml")).Bundles() {
		for _, target := range bundle.Targets {
			graph.AddTarget(target)
		}
	}

	affected := dag.NewSelector(graph, repoRoot).SelectAffected([]string{filepath.Join(repoRoot, "api", "rpm.yml")})

	ids := make([]string, 0, len(affected))
	for _, node := range affected {
		ids = append(ids, node.ID)
	}
	assert.Equal(t, []string{"api:app_build", "api:app_test"}, ids)
}
