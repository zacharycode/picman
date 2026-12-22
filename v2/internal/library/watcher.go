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
	// WatchAssetsChanged: the directories in WatchChange.Folders changed.
	WatchAssetsChanged WatchChangeKind = iota
	// WatchSettingsOnly: only .picman/settings.json changed.
	WatchSettingsOnly
	// WatchEverything: the root itself changed or the system lost events; rescan all.
	WatchEverything
)

// WatchChange is one debounced batch of watcher hints.
type WatchChange struct {
	Kind     WatchChangeKind
	Settings bool     // .picman/settings.json may have changed too
	Folders  []string // catalog folder slashes ("/A/B") for WatchAssetsChanged
}

// StartWatcher watches a Picman library recursively using MyGo's native FSEvents watcher
// with 250ms debouncing, ignoring .picman/cache and .picman/trash to prevent refresh loops.
func StartWatcher(ctx context.Context, root string, onChange func(WatchChange)) (func(), error) {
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
			// Written by Picman itself (and by other devices); read when a library opens.
			if slash == ".picman/sync" || strings.HasPrefix(slash, ".picman/sync/") {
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
			if onChange != nil {
				onChange(classifyHints(events))
			}
		}
	}()

	return func() {
		cancel()
		_ = w.Close()
	}, nil
}

func classifyHints(events []mygo.FileEvent) WatchChange {
	var ch WatchChange
	var dirs []string
	for _, ev := range events {
		rel := strings.Trim(filepath.ToSlash(ev.Path), "/")
		switch {
		case rel == "" || rel == ".":
			// The root changed directly, or the system lost events: look at everything.
			ch.Kind = WatchEverything
		case rel == ".picman" || strings.HasPrefix(rel, ".picman/"):
			ch.Settings = true
		default:
			dirs = append(dirs, rel)
		}
	}
	if ch.Kind == WatchEverything {
		return ch
	}
	ch.Folders = NormalizeHintFolders(dirs)
	if len(ch.Folders) == 0 {
		if ch.Settings {
			ch.Kind = WatchSettingsOnly
		}
		return ch
	}
	ch.Kind = WatchAssetsChanged
	return ch
}
