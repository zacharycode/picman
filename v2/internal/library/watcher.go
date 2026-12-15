package library

import (
	"context"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo"
)

type WatchChangeKind int

const (
	WatchAssetsChanged WatchChangeKind = iota
	WatchSettingsOnly
)

// StartWatcher watches a Picman library recursively using MyGo's native FSEvents watcher
// with 250ms debouncing, ignoring .picman/cache and .picman/trash to prevent refresh loops.
func StartWatcher(ctx context.Context, root string, onChange func(WatchChangeKind)) (func(), error) {
	watchCtx, cancel := context.WithCancel(ctx)
	w, err := mygo.WatchFiles(watchCtx, root, mygo.FileWatchOptions{
		Recursive: true,
		HintsOnly: true,
		Debounce:  250 * time.Millisecond,
		MaxDelay:  600 * time.Millisecond,
		Ignore: func(rel string, isDir bool) bool {
			slash := filepath.ToSlash(rel)
			if slash == ".picman/cache" || strings.HasPrefix(slash, ".picman/cache/") {
				return true
			}
			if slash == ".picman/trash" || strings.HasPrefix(slash, ".picman/trash/") {
				return true
			}
			// Ignore other hidden directories like .git or .DS_Store, but keep .picman and .picman.folder.json
			base := filepath.Base(slash)
			if isDir && strings.HasPrefix(base, ".") && base != ".picman" {
				return true
			}
			return false
		},
	})
	if err != nil {
		cancel()
		return nil, err
	}

	go func() {
		defer w.Close()
		for {
			events, err := w.Next(watchCtx)
			if err != nil {
				return
			}
			if len(events) == 0 {
				continue
			}
			onlySettings := true
			for _, ev := range events {
				rel := filepath.ToSlash(ev.Path)
				if rel != ".picman" && rel != ".picman/settings.json" {
					onlySettings = false
					break
				}
			}
			if onChange != nil {
				if onlySettings {
					onChange(WatchSettingsOnly)
				} else {
					onChange(WatchAssetsChanged)
				}
			}
		}
	}()

	return func() {
		cancel()
		_ = w.Close()
	}, nil
}
