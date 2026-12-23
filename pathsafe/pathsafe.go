package pathsafe

import (
	"fmt"
	"path/filepath"
	"strings"
)

func Contains(root, path string) bool {
	root = filepath.Clean(root)
	path = filepath.Clean(path)
	if path == root {
		return true
	}
	return strings.HasPrefix(path, root+string(filepath.Separator))
}

func Resolve(root, rel string) (string, error) {
	joined := filepath.Join(root, rel)
	if !Contains(root, joined) {
		return "", fmt.Errorf("path %q escapes %q", rel, root)
	}
	return joined, nil
}
