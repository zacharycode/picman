package uiapp

import (
	"sync"

	"github.com/egoist/mygo/ui"
)

// Each place in the library keeps its own view: Inbox in the timeline and
// the other folders as a waterfall, say. A place shows the view last chosen
// there; places never set show the default view, the one the app had before
// views were kept per folder.
type folderViews struct {
	mu     sync.Mutex
	def    ViewMode
	byKey  map[string]ViewMode
	inited bool
}

var folderViewsOf = map[*AppState]*folderViews{}

func (a *AppState) views() *folderViews {
	v := folderViewsOf[a]
	if v == nil {
		v = &folderViews{def: a.viewMode.Peek(), byKey: map[string]ViewMode{}}
		for k, m := range a.prefs.FolderViews {
			if mode, ok := parseViewMode(m); ok {
				v.byKey[k] = mode
			}
		}
		folderViewsOf[a] = v
	}
	return v
}

func parseViewMode(m string) (ViewMode, bool) {
	switch mode := ViewMode(m); mode {
	case ViewAdaptive, ViewMasonry, ViewList, "timeline":
		return mode, true
	}
	return "", false
}

// viewKey names the place the gallery shows: a folder of a library, or one
// of its other pages (favorites, untagged and the like).
func (a *AppState) viewKey() string {
	root := ""
	if a.catalog != nil {
		root = a.catalog.Root
	}
	if nav := a.navSection.Peek(); nav != NavLibrary {
		return root + "\x1f#" + string(nav)
	}
	return root + "\x1f" + a.activeFolder.Peek()
}

func (v *folderViews) of(key string) ViewMode {
	v.mu.Lock()
	defer v.mu.Unlock()
	if m, ok := v.byKey[key]; ok {
		return m
	}
	return v.def
}

func (v *folderViews) set(key string, mode ViewMode) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if mode == v.def {
		delete(v.byKey, key)
	} else {
		v.byKey[key] = mode
	}
}

// saved is what goes in the preferences.
func (v *folderViews) saved() (ViewMode, map[string]string) {
	v.mu.Lock()
	defer v.mu.Unlock()
	out := make(map[string]string, len(v.byKey))
	for k, m := range v.byKey {
		out[k] = string(m)
	}
	return v.def, out
}

// followFolderViews shows each place in its own view as the user moves
// between them.
func (a *AppState) followFolderViews() {
	v := a.views()
	apply := func() {
		if m := v.of(a.viewKey()); m != a.viewMode.Peek() {
			a.viewMode.Set(m)
		}
	}
	apply()
	ui.WatchFunc(func() string {
		_ = a.navSection.Get()
		_ = a.activeFolder.Get()
		_ = a.libraryRev.Get()
		return a.viewKey()
	}, func(prev, key string) {
		if prev != key {
			apply()
		}
	}, nil)
}
