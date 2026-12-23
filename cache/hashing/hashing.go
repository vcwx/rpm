package hashing

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"

	"github.com/vcwx/rpm/glob"
)

func HashInputs(repoRoot string, bundleRoot string, patterns []string, outputs ...string) (string, error) {
	var allFiles []string

	resolvedOutputs := glob.ResolveOutputs(repoRoot, bundleRoot, outputs)

	for _, pattern := range patterns {
		fullPattern := glob.Resolve(repoRoot, bundleRoot, pattern)
		if !glob.Contained(repoRoot, fullPattern) {
			return "", fmt.Errorf("input pattern %q escapes repository root", pattern)
		}

		matches, err := glob.ExpandInput(fullPattern, resolvedOutputs)
		if err != nil {
			return "", fmt.Errorf("failed to expand glob pattern %s: %w", pattern, err)
		}
		allFiles = append(allFiles, matches...)
	}

	sort.Strings(allFiles)

	h := sha256.New()
	for _, file := range allFiles {
		info, err := os.Stat(file)
		if err != nil {
			continue
		}
		if !info.Mode().IsRegular() {
			continue
		}

		fileHash, err := HashFile(file)
		if err != nil {
			return "", err
		}

		rel, err := filepath.Rel(repoRoot, file)
		if err != nil {
			rel = file
		}
		h.Write([]byte(rel))
		h.Write([]byte{0})
		h.Write([]byte(fileHash))
		h.Write([]byte{0})
	}

	return "sha256:" + hex.EncodeToString(h.Sum(nil)), nil
}

func CombineHash(components ...string) string {
	h := sha256.New()
	for _, component := range components {
		h.Write([]byte(component))
		h.Write([]byte{0})
	}
	return "sha256:" + hex.EncodeToString(h.Sum(nil))
}

func HashFile(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", fmt.Errorf("failed to open file %s: %w", path, err)
	}
	defer func() { _ = f.Close() }()

	h := sha256.New()
	if _, err = io.Copy(h, f); err != nil {
		return "", fmt.Errorf("failed to hash file %s: %w", path, err)
	}

	return hex.EncodeToString(h.Sum(nil)), nil
}
