package docker

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"math/big"
	"os"
	"path/filepath"
	"sync"

	"github.com/vcwx/rpm/files"
)

func namedVolumesPath(cacheDir string) string {
	return filepath.Join(cacheDir, "env-volumes.json")
}

func anonymousVolumesPath(cacheDir string) string {
	return filepath.Join(cacheDir, "env-anonymous-volumes.json")
}

type VolumeNamer interface {
	Name(ctx context.Context, blueprint string, dependency string, path string) (string, error)
}

type randomDigitsFunc func() (string, error)

type MemoryVolumeNamer struct {
	projectName string
	random      randomDigitsFunc
	mu          sync.Mutex
	entries     volumeCache
}

func NewMemoryVolumeNamer(projectName string) *MemoryVolumeNamer {
	return &MemoryVolumeNamer{
		projectName: projectName,
		random:      randomSixDigits,
		entries:     make(volumeCache),
	}
}

func (n *MemoryVolumeNamer) Name(_ context.Context, blueprint string, dependency string, path string) (string, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	return volumeName(n.entries, n.projectName, blueprint, dependency, path, n.random)
}

type FileVolumeNamer struct {
	path        string
	projectName string
	random      randomDigitsFunc
	mu          sync.Mutex
}

func NewFileVolumeNamer(path string, projectName string) *FileVolumeNamer {
	return &FileVolumeNamer{path: path, projectName: projectName, random: randomSixDigits}
}

func (n *FileVolumeNamer) Name(_ context.Context, blueprint string, dependency string, path string) (string, error) {
	n.mu.Lock()
	defer n.mu.Unlock()

	cache, err := readVolumeCache[map[string]map[string]string](n.path)
	if err != nil {
		return "", err
	}
	name, err := volumeName(cache, n.projectName, blueprint, dependency, path, n.random)
	if err != nil {
		return "", err
	}
	if err := writeVolumeCache(n.path, cache); err != nil {
		return "", err
	}
	return name, nil
}

func recordAnonymousVolumes(path string, blueprint string, names []string) error {
	cache, err := readVolumeCache[[]string](path)
	if err != nil {
		return err
	}
	cache[blueprint] = append(cache[blueprint], names...)
	return writeVolumeCache(path, cache)
}

func PruneVolumeCache(path string, blueprint string) error {
	cache, err := readVolumeCache[json.RawMessage](path)
	if err != nil {
		return err
	}
	if _, ok := cache[blueprint]; !ok {
		return nil
	}
	delete(cache, blueprint)
	return writeVolumeCache(path, cache)
}

type volumeCache map[string]map[string]map[string]string

func volumeName(cache volumeCache, projectName string, blueprint string, dependency string, path string, random randomDigitsFunc) (string, error) {
	if cache[blueprint] == nil {
		cache[blueprint] = make(map[string]map[string]string)
	}
	if cache[blueprint][dependency] == nil {
		cache[blueprint][dependency] = make(map[string]string)
	}
	if name := cache[blueprint][dependency][path]; name != "" {
		return name, nil
	}
	suffix, err := random()
	if err != nil {
		return "", err
	}
	name := fmt.Sprintf("%s-%s-%s-%s", sanitize(projectName), sanitize(dependency), sanitize(blueprint), suffix)
	cache[blueprint][dependency][path] = name
	return name, nil
}

func readVolumeCache[T any](path string) (map[string]T, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return make(map[string]T), nil
		}
		return nil, err
	}
	if len(data) == 0 {
		return make(map[string]T), nil
	}
	var cache map[string]T
	if err := json.Unmarshal(data, &cache); err != nil {
		return nil, err
	}
	if cache == nil {
		cache = make(map[string]T)
	}
	return cache, nil
}

func writeVolumeCache[T any](path string, cache map[string]T) error {
	data, err := json.MarshalIndent(cache, "", "  ")
	if err != nil {
		return err
	}
	return files.WriteAtomic(path, append(data, '\n'), 0600)
}

func randomSixDigits() (string, error) {
	n, err := rand.Int(rand.Reader, big.NewInt(1000000))
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%06d", n.Int64()), nil
}
