package glob

import (
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/bmatcuk/doublestar/v4"
	"github.com/vcwx/rpm/pathsafe"
)

const anyDepth = "/**/"

var (
	specialCharacters = strings.NewReplacer(`\`, `\\`, "*", `\*`, "?", `\?`, "[", `\[`, "]", `\]`, "{", `\{`, "}", `\}`)
	skippedDirs       = map[string]bool{".git": true, ".rpm": true, "node_modules": true, ".venv": true, "__pycache__": true}
)

func Escape(path string) string {
	return specialCharacters.Replace(path)
}

func Unescape(pattern string) string {
	var path strings.Builder
	for i := 0; i < len(pattern); i++ {
		if pattern[i] == '\\' && i+1 < len(pattern) {
			i++
		}
		path.WriteByte(pattern[i])
	}
	return path.String()
}

func Resolve(repoRoot, bundleRoot, pattern string) string {
	if rooted, ok := strings.CutPrefix(pattern, "//"); ok {
		return filepath.Join(Escape(repoRoot), rooted)
	}
	if filepath.IsAbs(pattern) {
		pattern = filepath.Clean(pattern)
		if inRepo, ok := strings.CutPrefix(pattern, repoRoot); ok {
			return Escape(repoRoot) + inRepo
		}
		return pattern
	}
	return filepath.Join(Escape(bundleRoot), pattern)
}

func ResolveOutput(repoRoot, bundleRoot, output string) string {
	if !strings.Contains(output, "*") {
		output = Escape(output)
	}
	if rooted, ok := strings.CutPrefix(output, "//"); ok {
		return filepath.Join(Escape(repoRoot), rooted)
	}
	return filepath.Join(Escape(bundleRoot), output)
}

func ResolveOutputs(repoRoot, bundleRoot string, outputs []string) []string {
	resolved := make([]string, 0, len(outputs))
	for _, output := range outputs {
		resolved = append(resolved, ResolveOutput(repoRoot, bundleRoot, output))
	}
	return resolved
}

func ResolveIgnored(repoRoot, bundleRoot string, watched, ignored []string) []string {
	folders := []string{bundleRoot}
	for _, pattern := range watched {
		for _, folder := range Bases(pattern) {
			if !pathsafe.Contains(bundleRoot, folder) && !slices.Contains(folders, folder) {
				folders = append(folders, folder)
			}
		}
	}

	var resolved []string
	for _, pattern := range ignored {
		if strings.HasPrefix(pattern, "//") || pathsafe.Contains(repoRoot, pattern) || strings.HasPrefix(filepath.Clean(pattern)+"/", "../") {
			resolved = append(resolved, Resolve(repoRoot, bundleRoot, pattern))
			continue
		}
		for _, folder := range folders {
			resolved = append(resolved, filepath.Join(Escape(folder), "**", pattern))
		}
	}
	return resolved
}

func Contained(root, pattern string) bool {
	return !slices.ContainsFunc(alternatives(pattern), func(alternative string) bool {
		return !pathsafe.Contains(Escape(root), alternative)
	})
}

func Match(pattern, path string) bool {
	return slices.ContainsFunc(alternatives(pattern), func(alternative string) bool {
		matched, err := doublestar.PathMatch(alternative, path)
		return err == nil && matched
	})
}

func MatchTree(pattern, path string) bool {
	return Match(filepath.Join(pattern, "**"), path)
}

func MatchInput(pattern string, outputs []string, path string) bool {
	return Match(pattern, path) || slices.ContainsFunc(alternatives(pattern), func(alternative string) bool {
		return namesFolder(alternative) && inFolder(alternative, outputs, path)
	})
}

func MatchIgnored(ignored []string, path string) bool {
	return slices.ContainsFunc(ignored, func(pattern string) bool {
		return MatchTree(pattern, path) && !slices.ContainsFunc(ignored, func(other string) bool {
			return overrides(other, pattern, path)
		})
	})
}

func MayContainMatch(pattern, dir string) bool {
	names := strings.Split(filepath.ToSlash(dir), "/")
	return slices.ContainsFunc(alternatives(pattern), func(alternative string) bool {
		segments := strings.Split(filepath.ToSlash(alternative), "/")
		for i, name := range names {
			if i == len(segments) || segments[i] == "**" {
				return true
			}
			if matched, err := doublestar.Match(segments[i], name); err == nil && !matched {
				return false
			}
		}
		return true
	})
}

func Bases(pattern string) []string {
	var bases []string
	for _, alternative := range alternatives(pattern) {
		base, _ := split(alternative)
		bases = append(bases, base)
	}
	return bases
}

func SkipsDir(name string) bool {
	return skippedDirs[name]
}

func Expand(pattern string) ([]string, error) {
	return expand(pattern, doublestar.WithFilesOnly())
}

func ExpandInput(pattern string, outputs []string) ([]string, error) {
	files, err := Expand(pattern)
	if err != nil {
		return nil, err
	}
	for _, alternative := range alternatives(pattern) {
		if !namesFolder(alternative) {
			continue
		}
		folders, err := expand(alternative)
		if err != nil {
			return nil, err
		}
		for _, folder := range folders {
			_ = filepath.WalkDir(folder+string(filepath.Separator), func(path string, entry fs.DirEntry, err error) error {
				if err != nil {
					return nil
				}
				if entry.IsDir() {
					if SkipsDir(entry.Name()) || matchesAny(outputs, path) {
						return filepath.SkipDir
					}
					return nil
				}
				if inFolder(alternative, outputs, path) {
					files = append(files, path)
				}
				return nil
			})
		}
	}
	slices.Sort(files)
	return slices.Compact(files), nil
}

func expand(pattern string, recursiveOptions ...doublestar.GlobOption) ([]string, error) {
	var matches []string
	for _, alternative := range alternatives(pattern) {
		base, rest := split(alternative)
		if rest == "" {
			if _, err := os.Lstat(base); err == nil {
				matches = append(matches, base)
			}
			continue
		}
		var options []doublestar.GlobOption
		if strings.Contains(rest, "**") {
			options = append(recursiveOptions, doublestar.WithNoFollow())
		}
		found, err := doublestar.Glob(os.DirFS(base), rest, options...)
		if err != nil {
			return nil, err
		}
		for _, match := range found {
			matches = append(matches, filepath.Join(base, filepath.FromSlash(match)))
		}
	}
	slices.Sort(matches)
	return slices.Compact(matches), nil
}

func namesFolder(pattern string) bool {
	return !hasWildcard(path.Base(filepath.ToSlash(pattern)))
}

func inFolder(pattern string, outputs []string, file string) bool {
	base, rest := split(pattern)
	if rest == "" {
		base = filepath.Dir(base)
	}
	if !pathsafe.Contains(base, file) {
		return false
	}
	found := false
	for current := file; current != base; current = filepath.Dir(current) {
		if matchesAny(outputs, current) {
			return false
		}
		if current == file {
			continue
		}
		if SkipsDir(filepath.Base(current)) {
			return false
		}
		found = found || Match(pattern, current)
	}
	return found
}

func matchesAny(patterns []string, path string) bool {
	return slices.ContainsFunc(patterns, func(pattern string) bool { return Match(pattern, path) })
}

func overrides(other, pattern, path string) bool {
	outer, name, ok := strings.Cut(pattern, anyDepth)
	inner, otherName, _ := strings.Cut(other, anyDepth)
	if !ok || name != otherName || len(inner) <= len(outer) {
		return false
	}
	folder := Unescape(inner)
	return pathsafe.Contains(folder, path) || pathsafe.Contains(path, folder)
}

func split(pattern string) (string, string) {
	segments := strings.Split(filepath.ToSlash(pattern), "/")
	wildcard := slices.IndexFunc(segments, hasWildcard)
	switch wildcard {
	case -1:
		return filepath.Clean(Unescape(pattern)), ""
	case 0:
		return ".", pattern
	default:
		return filepath.Clean(Unescape(strings.Join(segments[:wildcard], "/") + "/")), strings.Join(segments[wildcard:], "/")
	}
}

func hasWildcard(pattern string) bool {
	for i := 0; i < len(pattern); i++ {
		switch pattern[i] {
		case '\\':
			i++
		case '*', '?', '[':
			return true
		}
	}
	return false
}

func alternatives(pattern string) []string {
	for i := 0; i < len(pattern); i++ {
		switch pattern[i] {
		case '\\':
			i++
		case '{':
			if options, rest := splitBraces(pattern[i+1:]); len(options) > 1 {
				var expanded []string
				for _, option := range options {
					expanded = append(expanded, alternatives(pattern[:i]+option+rest)...)
				}
				return expanded
			}
			pattern = pattern[:i] + `\` + pattern[i:]
			i++
		case '}':
			pattern = pattern[:i] + `\` + pattern[i:]
			i++
		}
	}
	return []string{filepath.Clean(pattern)}
}

func splitBraces(pattern string) ([]string, string) {
	var options []string
	depth, start := 0, 0
	for i := 0; i < len(pattern); i++ {
		switch pattern[i] {
		case '\\':
			i++
		case '{':
			depth++
		case ',':
			if depth == 0 {
				options = append(options, pattern[start:i])
				start = i + 1
			}
		case '}':
			if depth == 0 {
				return append(options, pattern[start:i]), pattern[i+1:]
			}
			depth--
		}
	}
	return nil, ""
}
