package reload

import (
	"context"
	"time"

	"github.com/vcwx/rpm/watcher"
)

type Target struct {
	Ref      string
	Patterns []string
	Ignore   []string
}

type Change struct {
	Ref      string
	Path     string
	Received time.Time
}

func Watch(ctx context.Context, targets []Target, debounce time.Duration, onChange func(Change)) error {
	failed := make(chan error, len(targets))
	for _, target := range targets {
		w, err := watcher.NewWatcher(target.Patterns, target.Ignore, debounce, func(path string, received time.Time) {
			onChange(Change{Ref: target.Ref, Path: path, Received: received})
		})
		if err != nil {
			return err
		}
		go func() {
			failed <- w.Start(ctx)
		}()
	}

	select {
	case <-ctx.Done():
		return nil
	case err := <-failed:
		return err
	}
}
