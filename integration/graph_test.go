package integration

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestIntegration_GraphPrintsTargetsInStableOrder(t *testing.T) {
	repoRoot := graphRepo(t)
	expected := map[string]string{
		"text": `Bundles:
  - api
  - web

Targets:
  api:app_build -> [api:assets_build, web:app_build]
  api:assets_build
  api:deploy -> [api:app_build]
  web:app_build
`,
		"dot": `digraph rpm {
  rankdir=LR;
  "api:app_build";
  "api:app_build" -> "api:assets_build";
  "api:app_build" -> "web:app_build";
  "api:assets_build";
  "api:deploy";
  "api:deploy" -> "api:app_build";
  "web:app_build";
}
`,
		"json": `{"nodes": [
			{"id": "api:app_build", "bundle": "api", "name": "app_build"},
			{"id": "api:assets_build", "bundle": "api", "name": "assets_build"},
			{"id": "api:deploy", "bundle": "api", "name": "deploy"},
			{"id": "web:app_build", "bundle": "web", "name": "app_build"}
		], "edges": [
			{"from": "api:app_build", "to": "api:assets_build"},
			{"from": "api:app_build", "to": "web:app_build"},
			{"from": "api:deploy", "to": "api:app_build"}
		]}`,
	}
	for format, output := range expected {
		t.Run(format, func(t *testing.T) {
			for range 10 {
				actual := runLoggingCommand(t, repoRoot, "graph", "--format", format)
				if format == "json" {
					require.JSONEq(t, output, actual)
					continue
				}
				require.Equal(t, output, actual)
			}
		})
	}
}

func TestIntegration_GraphIsLimitedToRequestedTarget(t *testing.T) {
	repoRoot := graphRepo(t)
	tests := []struct {
		name     string
		args     []string
		expected string
	}{
		{
			name: "dot dependencies",
			args: []string{"--format", "dot", "api:app_build"},
			expected: `digraph rpm {
  rankdir=LR;
  "api:app_build";
  "api:app_build" -> "api:assets_build";
  "api:app_build" -> "web:app_build";
  "api:assets_build";
  "web:app_build";
}
`,
		},
		{
			name: "dot dependents",
			args: []string{"--format", "dot", "--reverse", "web:app_build"},
			expected: `digraph rpm {
  rankdir=LR;
  "api:app_build";
  "web:app_build" -> "api:app_build";
  "api:deploy";
  "api:app_build" -> "api:deploy";
  "web:app_build";
}
`,
		},
		{
			name: "json dependents",
			args: []string{"--format", "json", "--reverse", "web:app_build"},
			expected: `{
  "nodes": [
    {
      "id": "api:app_build",
      "bundle": "api",
      "name": "app_build"
    },
    {
      "id": "api:deploy",
      "bundle": "api",
      "name": "deploy"
    },
    {
      "id": "web:app_build",
      "bundle": "web",
      "name": "app_build"
    }
  ],
  "edges": [
    {
      "from": "api:app_build",
      "to": "web:app_build"
    },
    {
      "from": "api:deploy",
      "to": "api:app_build"
    }
  ]
}
`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, tt.expected, runLoggingCommand(t, repoRoot, append([]string{"graph"}, tt.args...)...))
		})
	}
}

func graphRepo(t *testing.T) string {
	t.Helper()
	repoRoot := t.TempDir()
	files := map[string]string{
		"repo.yml": "project:\n  name: graph\n",
		"api/rpm.yml": `name: api
targets:
  - name: deploy
    deps: [':app_build']
    cmd: 'true'
  - name: app_build
    deps: [':assets_build', 'web:app_build']
    cmd: 'true'
  - name: assets_build
    cmd: 'true'
`,
		"web/rpm.yml": "name: web\ntargets:\n  - name: app_build\n    cmd: 'true'\n",
	}
	for path, content := range files {
		path = filepath.Join(repoRoot, path)
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0755))
		require.NoError(t, os.WriteFile(path, []byte(content), 0644))
	}
	return repoRoot
}
