package glob

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestResolve(t *testing.T) {
	tests := []struct {
		name     string
		pattern  string
		expected string
	}{
		{name: "bundle relative", pattern: "src/main.go", expected: "/repo/apps/api/src/main.go"},
		{name: "current directory", pattern: "./src/**", expected: "/repo/apps/api/src/**"},
		{name: "repository root", pattern: "//bin/output", expected: "/repo/bin/output"},
		{name: "only repository root", pattern: "//", expected: "/repo"},
		{name: "absolute", pattern: "/absolute/path", expected: "/absolute/path"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.expected, Resolve("/repo", "/repo/apps/api", tt.pattern))
		})
	}
}

func TestMatch(t *testing.T) {
	tests := []struct {
		name     string
		pattern  string
		path     string
		expected bool
	}{
		{
			name:     "match all go files",
			pattern:  "/repo/src/**/*.go",
			path:     "/repo/src/pkg/main.go",
			expected: true,
		},
		{
			name:     "no match wrong extension",
			pattern:  "/repo/src/**/*.go",
			path:     "/repo/src/pkg/main.py",
			expected: false,
		},
		{
			name:     "match with empty suffix",
			pattern:  "/repo/src/**",
			path:     "/repo/src/anything",
			expected: true,
		},
		{
			name:     "no match wrong prefix",
			pattern:  "/repo/src/**/*.go",
			path:     "/other/src/main.go",
			expected: false,
		},
		{
			name:     "match with slash suffix",
			pattern:  "/repo/src/**/",
			path:     "/repo/src/pkg/main.go",
			expected: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := Match(tt.pattern, tt.path)
			assert.Equal(t, tt.expected, result)
		})
	}
}

func TestExpand(t *testing.T) {
	tests := []struct {
		name          string
		setupFiles    []string
		pattern       string
		expectedCount int
	}{
		{
			name:          "simple glob",
			setupFiles:    []string{"a.go", "b.go", "c.txt"},
			pattern:       "*.go",
			expectedCount: 2,
		},
		{
			name:          "no double star",
			setupFiles:    []string{"a.go"},
			pattern:       "*.go",
			expectedCount: 1,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tmpDir := t.TempDir()

			for _, file := range tt.setupFiles {
				fullPath := filepath.Join(tmpDir, file)
				require.NoError(t, os.MkdirAll(filepath.Dir(fullPath), 0755))
				require.NoError(t, os.WriteFile(fullPath, []byte("content"), 0644))
			}

			pattern := filepath.Join(tmpDir, tt.pattern)
			matches, err := Expand(pattern)
			require.NoError(t, err)
			assert.Equal(t, tt.expectedCount, len(matches))
		})
	}
}

func TestExpandDoubleStar(t *testing.T) {
	tests := []struct {
		name          string
		setupFiles    []string
		pattern       string
		expectedCount int
	}{
		{
			name:          "match all go files recursively",
			setupFiles:    []string{"a.go", "pkg/b.go", "pkg/sub/c.go"},
			pattern:       "**/*.go",
			expectedCount: 3,
		},
		{
			name:          "match all files",
			setupFiles:    []string{"a.go", "b.txt", "pkg/c.go"},
			pattern:       "**",
			expectedCount: 3,
		},
		{
			name:          "no matches",
			setupFiles:    []string{"a.go", "b.go"},
			pattern:       "**/*.txt",
			expectedCount: 0,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tmpDir := t.TempDir()

			for _, file := range tt.setupFiles {
				fullPath := filepath.Join(tmpDir, file)
				require.NoError(t, os.MkdirAll(filepath.Dir(fullPath), 0755))
				require.NoError(t, os.WriteFile(fullPath, []byte("content"), 0644))
			}

			pattern := filepath.Join(tmpDir, tt.pattern)
			matches, err := Expand(pattern)
			require.NoError(t, err)
			assert.Equal(t, tt.expectedCount, len(matches))
		})
	}
}

func TestExpandDoubleStarDoesNotFollowSymlinks(t *testing.T) {
	root := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(root, "src"), 0755))
	require.NoError(t, os.WriteFile(filepath.Join(root, "src", "main.go"), []byte("content"), 0644))
	require.NoError(t, os.Symlink(root, filepath.Join(root, "src", "loop")))

	matches, err := Expand(filepath.Join(root, "**/*.go"))

	require.NoError(t, err)
	assert.Equal(t, []string{filepath.Join(root, "src", "main.go")}, matches)
}
