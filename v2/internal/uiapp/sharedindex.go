package uiapp

import (
	"path/filepath"
	"slices"
	"sync"
	"time"

	"picman/internal/library"
)

// The shared index (.picman/sync) follows the catalog and the text index at a distance:
// changes are gathered for a while and written once, because every write is an upload for
// Dropbox and a download for every other device.
const sharedIndexDelay = time.Minute

type sharedIndexState struct {
	sharedPending bool // a write is scheduled
	sharedMu      sync.Mutex
	device        string
}

// deviceID is this Mac's id in the shared index, or "" when it can't have one.
func (a *AppState) deviceID() string {
	if a.device == "" && a.settingsPath != "" {
		a.device, _ = library.DeviceID(filepath.Dir(a.settingsPath))
	}
	return a.device
}

func (a *AppState) sharesIndex() bool {
	return a.watchEnabled && a.catalog != nil && !a.isSample() && a.deviceID() != ""
}

func (a *AppState) scheduleSharedIndex() {
	if a.sharedPending || a.ctx == nil || !a.sharesIndex() {
		return
	}
	a.sharedPending = true
	ctx := a.ctx
	time.AfterFunc(sharedIndexDelay, func() {
		ctx.Post(func() {
			if !a.sharedPending {
				return // flushed meanwhile
			}
			a.sharedPending = false
			if write := a.sharedIndexWrite(); write != nil {
				go write()
			}
		})
	})
}

// flushSharedIndex writes a scheduled change now, before the library or the app closes.
func (a *AppState) flushSharedIndex() {
	if !a.sharedPending {
		return
	}
	a.sharedPending = false
	if write := a.sharedIndexWrite(); write != nil {
		write()
	}
}

// sharedIndexWrite snapshots the catalog on the UI thread; the result writes it anywhere.
func (a *AppState) sharedIndexWrite() func() {
	if !a.sharesIndex() {
		return nil
	}
	x := a.textIndex
	if x == nil || x.Root() != a.catalog.Root {
		// Not loaded yet. Writing now would publish an index without any text; the save
		// that follows loading writes the complete one.
		return nil
	}
	root, device, assets := a.catalog.Root, a.device, slices.Clone(a.catalog.Assets)
	return func() {
		a.sharedMu.Lock()
		defer a.sharedMu.Unlock()
		// Best effort: a full disk or an unplugged library is reported by the catalog save.
		_, _ = library.WriteSharedIndex(root, device, assets, x)
	}
}
