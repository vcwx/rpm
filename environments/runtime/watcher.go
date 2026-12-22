package runtime

import (
	"context"
	"time"

	"github.com/vcwx/rpm/reload"
)

type WatcherFactory struct{}

func NewWatcherFactory() *WatcherFactory {
	return &WatcherFactory{}
}

func (WatcherFactory) Watch(ctx context.Context, watches []Watch, debounce time.Duration, onChange func(reload.Change)) error {
	targets := make([]reload.Target, 0, len(watches))
	for _, watch := range watches {
		targets = append(targets, reload.Target{Ref: watch.Target, Patterns: watch.Roots, Ignore: watch.Ignore})
	}
	return reload.Watch(ctx, targets, debounce, onChange)
}
