package watcher

import (
	"context"
	"fmt"
	"io/fs"
	"path/filepath"
	"slices"
	"time"

	"github.com/fsnotify/fsnotify"
	"github.com/vcwx/rpm/glob"
	"github.com/vcwx/rpm/pathsafe"
)

const DefaultDebounce = 200 * time.Millisecond

type Watcher struct {
	patterns    []string
	ignore      []string
	onChange    func(path string, received time.Time)
	fsw         *fsnotify.Watcher
	debounce    time.Duration
	hasSelected map[string]bool
}

func NewWatcher(patterns []string, ignore []string, debounce time.Duration, onChange func(path string, received time.Time)) (*Watcher, error) {
	fsw, err := fsnotify.NewWatcher()
	if err != nil {
		return nil, fmt.Errorf("failed to create file watcher: %w", err)
	}
	if debounce <= 0 {
		debounce = DefaultDebounce
	}

	return &Watcher{
		patterns:    patterns,
		ignore:      ignore,
		onChange:    onChange,
		fsw:         fsw,
		debounce:    debounce,
		hasSelected: make(map[string]bool),
	}, nil
}

func (w *Watcher) Start(ctx context.Context) error {
	defer func() { _ = w.fsw.Close() }()

	for _, pattern := range w.patterns {
		for _, base := range glob.Bases(pattern) {
			w.watchNearest(base, base)
		}
	}

	debouncer := NewDebouncer(w.debounce)
	defer debouncer.Stop()

	for {
		select {
		case <-ctx.Done():
			return nil
		case err := <-w.fsw.Errors:
			return err
		case event := <-w.fsw.Events:
			received := time.Now()
			if changed, ok := w.changedPath(event); ok {
				debouncer.Trigger(func() { w.onChange(changed, received) })
			}
		}
	}
}

func (w *Watcher) changedPath(event fsnotify.Event) (string, bool) {
	if event.Has(fsnotify.Create) {
		if file, found := w.addDirectories(event.Name, event.Name); found {
			return file, true
		}
	}
	if event.Has(fsnotify.Remove | fsnotify.Rename) {
		if file, found := w.replaceDirectories(event); found {
			return file, true
		}
	}
	return event.Name, event.Has(fsnotify.Write|fsnotify.Create|fsnotify.Remove|fsnotify.Rename) && w.selects(event.Name)
}

func (w *Watcher) replaceDirectories(event fsnotify.Event) (string, bool) {
	if _, watched := w.hasSelected[event.Name]; !watched {
		return "", false
	}

	movedSelected := false
	for dir, hasSelected := range w.hasSelected {
		if pathsafe.Contains(event.Name, dir) {
			movedSelected = movedSelected || hasSelected && event.Has(fsnotify.Rename)
			_ = w.fsw.Remove(dir)
			delete(w.hasSelected, dir)
		}
	}

	for _, pattern := range w.patterns {
		for _, base := range glob.Bases(pattern) {
			if !pathsafe.Contains(event.Name, base) {
				continue
			}
			if file, found := w.watchNearest(base, event.Name); found {
				return file, true
			}
		}
	}
	return event.Name, movedSelected
}

func (w *Watcher) watchNearest(base, changed string) (string, bool) {
	for dir := base; ; dir = filepath.Dir(dir) {
		file, found := w.addDirectories(dir, changed)
		if _, watched := w.hasSelected[dir]; watched || dir == filepath.Dir(dir) {
			return file, found
		}
	}
}

func (w *Watcher) addDirectories(root, changed string) (string, bool) {
	selected, found := "", false
	_ = filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if !entry.IsDir() {
			if found && w.hasSelected[filepath.Dir(path)] || !w.selects(path) {
				return nil
			}
			if !found && pathsafe.Contains(changed, path) {
				selected, found = path, true
			}
			return nil
		}
		if glob.SkipsDir(entry.Name()) || glob.MatchIgnored(w.ignore, path) || !w.mayContainSelected(path) {
			return filepath.SkipDir
		}
		if err := w.fsw.Add(path); err != nil {
			return filepath.SkipDir
		}
		if _, watched := w.hasSelected[path]; !watched {
			w.hasSelected[path] = false
		}
		return nil
	})
	return selected, found
}

func (w *Watcher) selects(path string) bool {
	selected := slices.ContainsFunc(w.patterns, func(pattern string) bool {
		return glob.MatchTree(pattern, path)
	}) && !glob.MatchIgnored(w.ignore, path)
	if _, watched := w.hasSelected[filepath.Dir(path)]; selected && watched {
		w.hasSelected[filepath.Dir(path)] = true
	}
	return selected
}

func (w *Watcher) mayContainSelected(dir string) bool {
	return slices.ContainsFunc(w.patterns, func(pattern string) bool {
		return glob.MayContainMatch(pattern, dir)
	})
}
