package uiapp

import (
	"context"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"picman/internal/darwin"
	"picman/internal/imaging"
	"picman/internal/library"
	"picman/internal/protocol"
)

type ViewMode string

const (
	ViewAdaptive ViewMode = "adaptive"
	ViewMasonry  ViewMode = "masonry"
	ViewList     ViewMode = "list"
)

type NavSection string

const (
	NavLibrary   NavSection = "library"
	NavFavorites NavSection = "favorites"
	NavPending   NavSection = "pending"
	NavTrash     NavSection = "trash"
)

type ThumbFilterState string

const (
	ThumbFilterAll       ThumbFilterState = "all"
	ThumbFilterGenerated ThumbFilterState = "generated"
	ThumbFilterPending   ThumbFilterState = "pending"
)

type ActiveModal string

const (
	ModalNone      ActiveModal = ""
	ModalSettings  ActiveModal = "settings"
	ModalBatch     ActiveModal = "batch"
	ModalMove      ActiveModal = "move"
	ModalRename    ActiveModal = "rename"
	ModalNewFolder ActiveModal = "new_folder"
	ModalRenameDir ActiveModal = "rename_folder"
	ModalCollect   ActiveModal = "collect"
	ModalOCR       ActiveModal = "ocr"
)

type CollectDraft struct {
	Preview    *ui.Bitmap
	FilePaths  []string
	ImageBytes []byte
	Title      string
	SourceURL  string
}

type AppState struct {
	workspaceState
	ctx    *ui.Context
	window *mygo.Window

	// Core data & caches
	catalog      *library.Catalog
	texCache     *imaging.TextureCache
	thumbHashes  *imaging.ThumbHashCache
	gallery      *GalleryState
	lightbox     *LightboxState
	prefs        protocol.AppSettings
	settingsPath string

	// Background lifecycle
	watchEnabled   bool
	initialLibrary string
	watchCancel    context.CancelFunc
	thumbCancel    context.CancelFunc
	prefsMu        sync.Mutex
	prefsTimer     *time.Timer
	scanSeq        uint64

	// Reactive UI signals
	libraryRev   *ui.Signal[uint64]
	filterRev    *ui.Signal[uint64]
	selectionRev *ui.Signal[uint64]
	texRev       *ui.Signal[uint64]
	trashRev     *ui.Signal[uint64]

	navSection    *ui.Signal[NavSection]
	activeFolder  *ui.Signal[string]
	activeTag     *ui.Signal[string]
	activeKind    *ui.Signal[protocol.AssetKind]
	thumbFilter   *ui.Signal[ThumbFilterState]
	searchQuery    *ui.Signal[string]
	folderSearch   *ui.Signal[string]
	colorIndex     *ui.Signal[int] // -1 = none, 0..len(ColorWall)-1
	colorMinShare  *ui.Signal[float64]
	customColorHex *ui.Signal[string] // exact swatch HEX when filtering from Inspector palette
	customColorLab library.OKLab

	viewMode     *ui.Signal[ViewMode]
	showCaptions *ui.Signal[bool]
	tileSize     *ui.Signal[float64]
	sortField    *ui.Signal[library.SortField]
	sortDesc     *ui.Signal[bool]
	themePref    *ui.Signal[string] // system | light | dark

	sidebarOpen      *ui.Signal[bool]
	inspectorOpen    *ui.Signal[bool]
	filterOpen       *ui.Signal[bool]
	sortOpen         *ui.Signal[bool]
	libraryMenuOpen  *ui.Signal[bool]
	folderSearchOpen *ui.Signal[bool]
	emojiOpen        *ui.Signal[bool]
	activeModal      *ui.Signal[ActiveModal]
	settingsTab      *ui.Signal[string] // "general" | "library" | "about"
	searchInputEl    ui.Element

	// Selection & visible slice
	visibleIdx  []int
	selectedSet map[int]bool // keys = visible positions in visibleIdx
	primaryVis  *ui.Signal[int]
	filterMs    *ui.Signal[float64]

	// Trash state
	trashItems []protocol.TrashItem

	// Thumbnail generation & cache stats
	thumbRunning  *ui.Signal[bool]
	thumbProgress *ui.Signal[string]

	// Modal working drafts
	modalInput   *ui.Signal[string]
	modalFolder  *ui.Signal[string]
	ocrRunning   *ui.Signal[bool]
	ocrText      *ui.Signal[string]
	ocrElapsedMs int64
	collectDraft CollectDraft
	batchResize  *ui.Signal[imaging.ResizeMode]
	batchMaxEdge *ui.Signal[float64]
	batchPercent *ui.Signal[float64]
	batchQuality *ui.Signal[float64]
	batchRunning *ui.Signal[bool]
	tagDraft     *ui.Signal[string]
	noteDraft    *ui.Signal[string]
	noteAssetID  string
	statusMsg    *ui.Signal[string]
}

func NewAppState(initialLibrary string) *AppState {
	prefs, path, prefErr := protocol.ReadAppSettings()
	inspOpen := true
	if prefs.InspectorVisible != nil {
		inspOpen = *prefs.InspectorVisible
	}
	showCaps := false
	if prefs.ShowCaptions != nil {
		showCaps = *prefs.ShowCaptions
	}
	vm := ViewAdaptive
	switch prefs.ViewMode {
	case "masonry":
		vm = ViewMasonry
	case "list":
		vm = ViewList
	}
	sf := library.SortName
	switch prefs.SortField {
	case "date":
		sf = library.SortDate
	case "size":
		sf = library.SortSize
	case "type":
		sf = library.SortType
	}

	thumbSz := prefs.ThumbSize
	if thumbSz < 90 || thumbSz > 240 {
		thumbSz = 160
	}

	theme := prefs.ThemePref
	if theme == "" {
		theme = "system"
	}

	a := &AppState{
		prefs:            prefs,
		settingsPath:     path,
		libraryRev:       ui.NewSignal[uint64](0),
		filterRev:        ui.NewSignal[uint64](0),
		selectionRev:     ui.NewSignal[uint64](0),
		texRev:           ui.NewSignal[uint64](0),
		trashRev:         ui.NewSignal[uint64](0),
		navSection:       ui.NewSignal(NavLibrary),
		activeFolder:     ui.NewSignal("/"),
		activeTag:        ui.NewSignal(""),
		activeKind:       ui.NewSignal(protocol.AssetKind("")),
		thumbFilter:      ui.NewSignal(ThumbFilterAll),
		searchQuery:      ui.NewSignal(""),
		folderSearch:     ui.NewSignal(""),
		colorIndex:       ui.NewSignal(-1),
		colorMinShare:    ui.NewSignal(0.15),
		customColorHex:   ui.NewSignal(""),
		viewMode:         ui.NewSignal(vm),
		showCaptions:     ui.NewSignal(showCaps),
		tileSize:         ui.NewSignal(thumbSz),
		sortField:        ui.NewSignal(sf),
		sortDesc:         ui.NewSignal(prefs.SortDir == "desc"),
		themePref:        ui.NewSignal(theme),
		sidebarOpen:      ui.NewSignal(true),
		inspectorOpen:    ui.NewSignal(inspOpen),
		filterOpen:       ui.NewSignal(false),
		sortOpen:         ui.NewSignal(false),
		libraryMenuOpen:  ui.NewSignal(false),
		folderSearchOpen: ui.NewSignal(false),
		emojiOpen:        ui.NewSignal(false),
		activeModal:      ui.NewSignal(ModalNone),
		settingsTab:      ui.NewSignal("general"),
		selectedSet:      make(map[int]bool, 32),
		primaryVis:       ui.NewSignal(-1),
		filterMs:         ui.NewSignal(0.0),
		thumbRunning:     ui.NewSignal(false),
		thumbProgress:    ui.NewSignal(""),
		modalInput:       ui.NewSignal(""),
		modalFolder:      ui.NewSignal("/Inbox"),
		ocrRunning:       ui.NewSignal(false),
		ocrText:          ui.NewSignal(""),
		batchResize:      ui.NewSignal(imaging.ResizeNone),
		batchMaxEdge:     ui.NewSignal(1920.0),
		batchPercent:     ui.NewSignal(50.0),
		batchQuality:     ui.NewSignal(80.0),
		batchRunning:     ui.NewSignal(false),
		tagDraft:         ui.NewSignal(""),
		noteDraft:        ui.NewSignal(""),
		statusMsg:        ui.NewSignal(""),
	}

	a.initWorkspace(prefErr)
	a.thumbHashes = imaging.NewThumbHashCache()
	a.texCache = imaging.NewTextureCache(0, func(metas []*imaging.DecodedMeta) {
		if a.ctx == nil {
			return
		}
		a.ctx.Post(func() {
			if a.catalog != nil {
				for _, meta := range metas {
					if meta == nil {
						continue
					}
					if idx := a.catalog.FindIndexByID(meta.Key); idx >= 0 {
						rec := &a.catalog.Assets[idx]
						if rec.SourcePath != meta.Path {
							continue
						}
						if meta.Width > 0 && meta.Height > 0 && (rec.Width == 0 || rec.Height == 0) {
							rec.Width = meta.Width
							rec.Height = meta.Height
						}
						if meta.ThumbHash != "" && rec.ThumbHash == "" {
							rec.ThumbHash = meta.ThumbHash
						}
						if len(meta.Palette) > 0 && len(rec.Palette) == 0 {
							rec.Palette = meta.Palette
							rec.PaletteOKLab = make([]library.OKLab, len(meta.Palette))
							rec.PaletteShares = make([]float32, len(meta.Palette))
							for i, sw := range meta.Palette {
								rec.PaletteOKLab[i] = library.RGBToOKLab(sw.R, sw.G, sw.B)
								rec.PaletteShares[i] = sw.Share
							}
						}
					}
				}
			}
			a.texRev.Update(func(v uint64) uint64 { return v + 1 })
		})
	})

	a.gallery = NewGalleryState(a)
	a.lightbox = NewLightboxState(a)
	a.initialLibrary = initialLibrary

	// If initialLibrary was explicitly passed (e.g. headless tests or CLI -library),
	// load immediately without starting OS file watcher until EnableFileWatcher() in App.WhenReady.
	if initialLibrary != "" {
		if st, err := os.Stat(initialLibrary); err == nil && st.IsDir() {
			a.OpenLibrarySync(initialLibrary)
		}
	}
	return a
}

// StartInReadyApp must be called inside mygo.App.WhenReady (after App.Run is active).
// It enables native FSEvents watching and opens the initial or last-used library safely.
func (a *AppState) StartInReadyApp() {
	a.watchEnabled = true
	if a.catalog != nil {
		a.openedLibrary()
		a.startWatcherForCurrent()
		return
	}
	target := a.initialLibrary
	if target == "" {
		target = a.prefs.LastLibraryRootPath
	}
	if target != "" {
		if st, err := os.Stat(target); err == nil && st.IsDir() {
			a.OpenLibrarySync(target)
			return
		}
	}
	if a.settingsPath != "" {
		if err := a.openSample(); err != nil {
			a.Toast("无法载入示例库：" + err.Error())
		}
	}
}
func (a *AppState) AttachWindow(w *mygo.Window) {
	a.window = w
}

func (a *AppState) Close() {
	if a.ocrCancel != nil {
		a.ocrCancel()
	}
	if a.collectCancel != nil {
		a.collectCancel()
	}
	if a.watchCancel != nil {
		a.watchCancel()
	}
	if a.thumbCancel != nil {
		a.thumbCancel()
	}
	a.scrollTimerMu.Lock()
	if a.scrollTimer != nil {
		a.scrollTimer.Stop()
		a.scrollTimer = nil
	}
	a.scrollTimerMu.Unlock()
	a.FlushPrefs()
	a.lightbox.CloseWorkers()
	a.texCache.Close()
	a.saveWrites.Wait()
	protocol.CloseAllThumbPacks()
}

func (a *AppState) Toast(msg string) {
	a.statusMsg.Set(msg)
	if a.ctx != nil && (strings.Contains(msg, "失败") || strings.Contains(msg, "无法") || strings.Contains(msg, "无效") || strings.Contains(msg, "没有图片")) {
		a.ctx.Toast(msg)
	}
}

func (a *AppState) ApplyTheme() {
	if a.ctx == nil {
		return
	}
	switch a.themePref.Peek() {
	case "light":
		a.ctx.SetTheme(PicmanLightTheme())
	case "dark":
		a.ctx.SetTheme(PicmanDarkTheme())
	default:
		a.ctx.SetThemes(PicmanLightTheme(), PicmanDarkTheme())
	}
}

func (a *AppState) ScheduleSavePrefs() {
	if a.prefErr != nil {
		return
	}
	a.prefsMu.Lock()
	defer a.prefsMu.Unlock()
	a.collectPrefs()

	insp := a.inspectorOpen.Peek()
	caps := a.showCaptions.Peek()
	a.prefs.InspectorVisible = &insp
	a.prefs.ShowCaptions = &caps
	a.prefs.ViewMode = string(a.viewMode.Peek())
	a.prefs.ThumbSize = a.tileSize.Peek()
	a.prefs.ThemePref = a.themePref.Peek()
	a.prefs.ActiveFolder = a.activeFolder.Peek()
	a.prefs.ActiveTag = a.activeTag.Peek()
	if a.prefs.ActiveTag == "" {
		a.prefs.ActiveTag = "all"
	}
	switch a.sortField.Peek() {
	case library.SortDate:
		a.prefs.SortField = "date"
	case library.SortSize:
		a.prefs.SortField = "size"
	case library.SortType:
		a.prefs.SortField = "type"
	default:
		a.prefs.SortField = "name"
	}
	if a.sortDesc.Peek() {
		a.prefs.SortDir = "desc"
	} else {
		a.prefs.SortDir = "asc"
	}
	if a.catalog != nil && !a.isSample() {
		a.prefs.LastLibraryRootPath = a.catalog.Root
		a.addRecentLibraryLocked(a.catalog.Root)
	}

	if a.prefsTimer != nil {
		a.prefsTimer.Stop()
	}
	snapshot := a.prefs
	snapshot.ScrollPositions = maps.Clone(a.prefs.ScrollPositions)
	a.prefVersion++
	version := a.prefVersion
	a.prefsTimer = time.AfterFunc(180*time.Millisecond, func() {
		a.prefsMu.Lock()
		defer a.prefsMu.Unlock()
		if version == a.prefVersion {
			_, _ = protocol.WriteAppSettings(snapshot)
		}
	})
}

func (a *AppState) FlushPrefs() {
	if a.prefErr != nil {
		return
	}
	a.ScheduleSavePrefs()
	a.prefsMu.Lock()
	if a.prefsTimer != nil {
		a.prefsTimer.Stop()
		a.prefsTimer = nil
	}
	a.prefVersion++
	_, _ = protocol.WriteAppSettings(a.prefs)
	a.prefsMu.Unlock()
}

func (a *AppState) addRecentLibraryLocked(root string) {
	clean := filepath.Clean(root)
	next := make([]string, 0, 6)
	next = append(next, clean)
	for _, r := range a.prefs.RecentLibraries {
		if r != clean && len(next) < 6 {
			next = append(next, r)
		}
	}
	a.prefs.RecentLibraries = next
}

// OpenLibrarySync loads snapshot immediately if valid, then verifies & starts FSEvents watcher.
func (a *AppState) OpenLibrarySync(root string) {
	abs, err := filepath.Abs(root)
	if err != nil {
		return
	}
	// Fast path: restore JSONL snapshot first if present
	cat, usedSnapshot := library.LoadFromSnapshot(abs)
	if !usedSnapshot || abs == a.sampleRoot() {
		usedSnapshot = false
		scanned, err := library.ScanDirectory(abs)
		if err != nil {
			a.Toast("无法打开资源库：" + err.Error())
			return
		}
		cat = scanned
		if abs != a.sampleRoot() {
			a.saveCatalog(cat)
		}
	}
	if settings, err := protocol.ReadLibrarySettings(abs); err == nil && len(settings.FolderOrder) > 0 {
		cat.ApplyFolderOrder(settings.FolderOrder)
	}
	if a.watchCancel != nil {
		a.watchCancel()
		a.watchCancel = nil
	}
	a.resetWorkspace()
	a.ClearSelection()
	a.scanSeq++
	seq := a.scanSeq

	a.catalog = cat
	a.texCache.SetLibraryRoot(abs)
	folder, tag := "/", ""
	if a.prefs.LastLibraryRootPath == abs {
		for _, f := range cat.Folders {
			if f.Path == a.prefs.ActiveFolder {
				folder = f.Path
			}
		}
		if slices.Contains(cat.Tags, a.prefs.ActiveTag) {
			tag = a.prefs.ActiveTag
		}
	}
	a.activeFolder.Set(folder)
	a.activeTag.Set(tag)
	a.navSection.Set(NavLibrary)
	a.refreshTrash()
	a.RecomputeFilter()
	if a.isSample() {
		a.sampleLayout()
	}
	a.RefreshCacheStats()
	a.libraryRev.Update(func(v uint64) uint64 { return v + 1 })
	a.ScheduleSavePrefs()

	// If restored from snapshot, reconcile against real files in background
	if usedSnapshot && a.ctx != nil {
		go func(targetRoot string, mySeq uint64) {
			fresh, err := library.ScanDirectory(targetRoot)
			if err != nil {
				return
			}
			// Preserve discovered thumbnails & palettes from snapshot where still valid
			a.mergeAndApplyFreshScan(fresh, mySeq)
		}(abs, seq)
	}

	// Start native FSEvents watcher only once mygo.App.Run() is active
	a.awaitReconcile = usedSnapshot && a.ctx == nil
	if a.watchEnabled && !a.isSample() {
		a.openedLibrary()
		a.startWatcherForCurrent()
	}
}

func (a *AppState) startWatcherForCurrent() {
	if a.catalog == nil {
		return
	}
	if a.watchCancel != nil {
		a.watchCancel()
		a.watchCancel = nil
	}
	abs := a.catalog.Root
	watchCtx, cancel := context.WithCancel(context.Background())
	a.watchCancel = cancel
	stop, err := library.StartWatcher(watchCtx, abs, func(kind library.WatchChangeKind) {
		if a.ctx == nil || watchCtx.Err() != nil {
			return
		}
		if kind == library.WatchSettingsOnly {
			a.ctx.Post(func() {
				if a.catalog == nil || a.catalog.Root != abs {
					return
				}
				if settings, err := protocol.ReadLibrarySettings(abs); err == nil {
					a.catalog.ApplyFolderOrder(settings.FolderOrder)
					a.libraryRev.Update(func(v uint64) uint64 { return v + 1 })
				}
			})
			return
		}
		a.ctx.Post(func() {
			if a.catalog != nil && a.catalog.Root == abs {
				a.RescanCurrentLibrary()
			}
		})
	})
	if err == nil {
		prevCancel := a.watchCancel
		a.watchCancel = func() {
			prevCancel()
			stop()
		}
	}
}

func (a *AppState) mergeAndApplyFreshScan(fresh *library.Catalog, expectedSeq uint64) {
	if a.ctx == nil {
		return
	}
	a.ctx.Post(func() {
		if expectedSeq != 0 && a.scanSeq != expectedSeq {
			return
		}
		if a.catalog == nil || a.catalog.Root != fresh.Root {
			return
		}
		if a.batchRunning.Peek() {
			a.indexBusy.Set(false)
			return
		}
		if a.catalog != nil && a.catalog.Root == fresh.Root {
			oldByID := make(map[string]*library.AssetRecord, len(a.catalog.Assets))
			for i := range a.catalog.Assets {
				oldByID[a.catalog.Assets[i].ID] = &a.catalog.Assets[i]
			}
			for i := range fresh.Assets {
				if old, ok := oldByID[fresh.Assets[i].ID]; ok && old.ModifiedNS == fresh.Assets[i].ModifiedNS && old.Bytes == fresh.Assets[i].Bytes {
					fresh.Assets[i].Width = old.Width
					fresh.Assets[i].Height = old.Height
					if !fresh.Assets[i].ThumbnailReady && old.ThumbnailReady {
						if packKey, isPack := protocol.ParsePackThumbURI(old.ThumbnailPath); isPack {
							if protocol.OpenThumbPack(fresh.Root).Has(packKey) {
								fresh.Assets[i].ThumbWidth = old.ThumbWidth
								fresh.Assets[i].ThumbHeight = old.ThumbHeight
								fresh.Assets[i].ThumbSizeKB = old.ThumbSizeKB
								fresh.Assets[i].ThumbnailReady = old.ThumbnailReady
								fresh.Assets[i].ThumbnailPath = old.ThumbnailPath
							}
						} else if _, e := os.Stat(old.ThumbnailPath); e == nil {
							fresh.Assets[i].ThumbWidth = old.ThumbWidth
							fresh.Assets[i].ThumbHeight = old.ThumbHeight
							fresh.Assets[i].ThumbSizeKB = old.ThumbSizeKB
							fresh.Assets[i].ThumbnailReady = old.ThumbnailReady
							fresh.Assets[i].ThumbnailPath = old.ThumbnailPath
						}
					}
					if fresh.Assets[i].ThumbHash == "" {
						fresh.Assets[i].ThumbHash = old.ThumbHash
					}
					fresh.Assets[i].Palette = old.Palette
					fresh.Assets[i].PaletteOKLab = old.PaletteOKLab
					fresh.Assets[i].PaletteShares = old.PaletteShares
				} else {
					a.texCache.Invalidate(fresh.Assets[i].ID)
					delete(a.failures, fresh.Assets[i].ID)
				}
			}
		}
		if settings, err := protocol.ReadLibrarySettings(fresh.Root); err == nil && len(settings.FolderOrder) > 0 {
			fresh.ApplyFolderOrder(settings.FolderOrder)
		}
		a.catalog = fresh
		a.RecomputeFilter()
		a.libraryRev.Update(func(v uint64) uint64 { return v + 1 })
		a.refreshTrash()
		a.saveCatalog(fresh)
		a.afterScan()
	})
}

func (a *AppState) RescanCurrentLibrary() {
	if a.catalog == nil {
		return
	}
	root := a.catalog.Root
	a.scanSeq++
	seq := a.scanSeq
	if a.ctx == nil {
		return
	}
	a.indexBusy.Set(true)
	go func() {
		fresh, err := library.ScanDirectory(root)
		if err != nil {
			a.ctx.Post(func() {
				if seq == a.scanSeq {
					a.indexBusy.Set(false)
					a.Toast(err.Error())
				}
			})
			return
		}
		a.mergeAndApplyFreshScan(fresh, seq)
	}()
}

func (a *AppState) PickAndOpenLibrary() {
	if a.batchRunning.Peek() {
		return
	}
	go func() {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
			Parent:            a.window,
			Title:             "选择 Picman 素材资源库目录",
			ButtonLabel:       "打开资源库",
			Directory:         true,
			CreateDirectories: true,
		})
		if err != nil || len(paths) == 0 {
			return
		}
		if a.ctx != nil {
			a.ctx.Post(func() {
				a.OpenLibrarySync(paths[0])
				a.Toast("已打开资源库：" + filepath.Base(paths[0]))
			})
		}
	}()
}

func (a *AppState) RecomputeFilter() {
	if a.catalog == nil {
		a.visibleIdx = nil
		a.filterRev.Update(func(v uint64) uint64 { return v + 1 })
		return
	}
	start := time.Now()

	q := library.FilterQuery{
		Folder:        a.activeFolder.Peek(),
		Tag:           a.activeTag.Peek(),
		Kind:          a.activeKind.Peek(),
		FavoritesOnly: a.navSection.Peek() == NavFavorites,
		Query:         a.searchQuery.Peek(),
	}
	if hex := a.customColorHex.Peek(); hex != "" {
		q.HasColor = true
		q.TargetColor = a.customColorLab
		q.ColorDist = 0.16
		q.ColorMinShare = float32(a.colorMinShare.Peek())
	} else if ci := a.colorIndex.Peek(); ci >= 0 && ci < len(ColorWall) {
		q.HasColor = true
		q.TargetColor = ColorWall[ci].Lab
		q.ColorDist = 0.17
		q.ColorMinShare = float32(a.colorMinShare.Peek())
	}

	selected, primary := a.selectionIDs()
	filtered := a.catalog.Filter(q, a.visibleIdx[:0])

	// Secondary thumbnail state filter
	tf := a.thumbFilter.Peek()
	if a.navSection.Peek() == NavPending {
		tf = ThumbFilterPending
	}
	if tf != ThumbFilterAll {
		kept := filtered[:0]
		for _, idx := range filtered {
			ready := a.catalog.Assets[idx].ThumbnailReady
			if (tf == ThumbFilterGenerated && ready) || (tf == ThumbFilterPending && !ready) {
				kept = append(kept, idx)
			}
		}
		filtered = kept
	}

	a.catalog.Sort(filtered, a.sortField.Peek(), a.sortDesc.Peek())
	a.visibleIdx = filtered
	a.remapSelection(selected, primary)
	a.filterMs.Set(float64(time.Since(start).Microseconds()) / 1000.0)
	a.filterRev.Update(func(v uint64) uint64 { return v + 1 })

	// Clean out-of-range selection
	if a.primaryVis.Peek() >= len(a.visibleIdx) {
		a.ClearSelection()
	}
}

// Selection helpers
func (a *AppState) ClearSelection() {
	clear(a.selectedSet)
	a.primaryVis.Set(-1)
	a.selectionRev.Update(func(v uint64) uint64 { return v + 1 })
}

func (a *AppState) SelectSingle(visPos int) {
	if visPos < 0 || visPos >= len(a.visibleIdx) {
		a.ClearSelection()
		return
	}
	clear(a.selectedSet)
	a.selectedSet[visPos] = true
	a.primaryVis.Set(visPos)
	a.syncNoteDraftForPrimary()
	a.selectionRev.Update(func(v uint64) uint64 { return v + 1 })
	if !a.lightbox.IsOpen() {
		a.lightbox.SchedulePrewarm(visPos)
	}
}

func (a *AppState) ToggleSelect(visPos int) {
	if visPos < 0 || visPos >= len(a.visibleIdx) {
		return
	}
	if a.selectedSet[visPos] {
		delete(a.selectedSet, visPos)
		if a.primaryVis.Peek() == visPos {
			next := -1
			for k := range a.selectedSet {
				next = k
				break
			}
			a.primaryVis.Set(next)
		}
	} else {
		a.selectedSet[visPos] = true
		a.primaryVis.Set(visPos)
	}
	a.syncNoteDraftForPrimary()
	a.selectionRev.Update(func(v uint64) uint64 { return v + 1 })
}

func (a *AppState) SelectRange(toVis int) {
	if toVis < 0 || toVis >= len(a.visibleIdx) {
		return
	}
	from := a.primaryVis.Peek()
	if from < 0 {
		a.SelectSingle(toVis)
		return
	}
	lo, hi := min(from, toVis), max(from, toVis)
	for i := lo; i <= hi; i++ {
		a.selectedSet[i] = true
	}
	a.primaryVis.Set(toVis)
	a.syncNoteDraftForPrimary()
	a.selectionRev.Update(func(v uint64) uint64 { return v + 1 })
}

func (a *AppState) SelectAllVisible() {
	clear(a.selectedSet)
	for i := range a.visibleIdx {
		a.selectedSet[i] = true
	}
	if len(a.visibleIdx) > 0 && a.primaryVis.Peek() < 0 {
		a.primaryVis.Set(0)
	}
	a.selectionRev.Update(func(v uint64) uint64 { return v + 1 })
}

func (a *AppState) SelectedCatalogIndices() []int {
	if len(a.selectedSet) == 0 {
		return nil
	}
	visPositions := make([]int, 0, len(a.selectedSet))
	for vp := range a.selectedSet {
		if vp >= 0 && vp < len(a.visibleIdx) {
			visPositions = append(visPositions, vp)
		}
	}
	sort.Ints(visPositions)
	out := make([]int, 0, len(visPositions))
	for _, vp := range visPositions {
		out = append(out, a.visibleIdx[vp])
	}
	return out
}

func (a *AppState) SelectedFilePaths() []string {
	if a.catalog == nil {
		return nil
	}
	idxs := a.SelectedCatalogIndices()
	paths := make([]string, 0, len(idxs))
	for _, idx := range idxs {
		paths = append(paths, a.catalog.Assets[idx].SourcePath)
	}
	return paths
}

func (a *AppState) PrimaryAsset() (*library.AssetRecord, int) {
	if a.catalog == nil {
		return nil, -1
	}
	vp := a.primaryVis.Peek()
	if vp < 0 || vp >= len(a.visibleIdx) {
		return nil, -1
	}
	idx := a.visibleIdx[vp]
	return &a.catalog.Assets[idx], idx
}

func (a *AppState) syncNoteDraftForPrimary() {
	asset, _ := a.PrimaryAsset()
	if asset == nil {
		a.noteAssetID = ""
		a.noteDraft.Set("")
		return
	}
	if a.noteAssetID != asset.ID {
		a.tagDraft.Set("")
		a.emojiOpen.Set(false)
		a.noteAssetID = asset.ID
		a.noteDraft.Set(asset.Note)
	}
}

// High-level user actions
func (a *AppState) ToggleFavoriteSelected() {
	if a.catalog == nil {
		return
	}
	idxs := a.SelectedCatalogIndices()
	if len(idxs) == 0 {
		return
	}
	// If any is not favorite, favorite all; else unfavorite all.
	wantFav := false
	for _, idx := range idxs {
		if !a.catalog.Assets[idx].Favorite {
			wantFav = true
			break
		}
	}
	for _, idx := range idxs {
		if err := a.catalog.SetFavorite(idx, wantFav); err != nil {
			a.Toast(err.Error())
			return
		}
	}
	a.RecomputeFilter()
	a.libraryRev.Update(func(v uint64) uint64 { return v + 1 })
	a.saveCatalog(a.catalog)
	if wantFav {
		a.Toast(fmt.Sprintf("已收藏 %d 个素材", len(idxs)))
	} else {
		a.Toast(fmt.Sprintf("已取消收藏 %d 个素材", len(idxs)))
	}
}

func (a *AppState) AddTagToSelected(tag string) {
	clean := strings.TrimSpace(tag)
	if clean == "" || a.catalog == nil {
		return
	}
	idxs := a.SelectedCatalogIndices()
	for _, idx := range idxs {
		if err := a.catalog.AddTag(idx, clean); err != nil {
			a.Toast(err.Error())
			return
		}
	}
	a.tagDraft.Set("")
	a.saveCatalog(a.catalog)
	a.RecomputeFilter()
	a.libraryRev.Update(func(v uint64) uint64 { return v + 1 })
}

func (a *AppState) RemoveTagFromPrimary(tag string) {
	_, idx := a.PrimaryAsset()
	if idx < 0 || a.catalog == nil {
		return
	}
	if err := a.catalog.RemoveTag(idx, tag); err != nil {
		a.Toast(err.Error())
		return
	}
	a.RecomputeFilter()
	a.saveCatalog(a.catalog)
	a.libraryRev.Update(func(v uint64) uint64 { return v + 1 })
}

func (a *AppState) CommitNotePrimary() {
	asset, idx := a.PrimaryAsset()
	if asset == nil || idx < 0 || a.catalog == nil {
		return
	}
	next := strings.TrimSpace(a.noteDraft.Peek())
	if next == asset.Note {
		return
	}
	if err := a.catalog.SetNote(idx, next); err != nil {
		a.Toast("保存备注失败：" + err.Error())
		return
	}
	a.saveCatalog(a.catalog)
	a.Toast("备注已保存")
}

func (a *AppState) RotateSelected(quarterTurns int) {
	if a.catalog == nil {
		return
	}
	idxs := a.SelectedCatalogIndices()
	if len(idxs) == 0 {
		return
	}
	count := 0
	for _, idx := range idxs {
		rec := &a.catalog.Assets[idx]
		if !imaging.CanModifyKind(rec.Kind) {
			continue
		}
		w, h, err := imaging.RotateFile(rec.SourcePath, quarterTurns)
		if err != nil {
			continue
		}
		a.updatedImage(rec, w, h)

		count++
	}
	if count > 0 {
		a.texRev.Update(func(v uint64) uint64 { return v + 1 })
		a.libraryRev.Update(func(v uint64) uint64 { return v + 1 })
		a.RecomputeFilter()
		a.saveCatalog(a.catalog)
		a.autoThumbnails()
		a.Toast(fmt.Sprintf("已旋转 %d 张图片", count))
	} else {
		a.Toast("无法旋转选中图片，请检查格式和写入权限")
	}
}

func (a *AppState) CopyPrimaryToClipboard() {
	asset, _ := a.PrimaryAsset()
	if asset == nil {
		return
	}
	if err := darwin.CopyImageToClipboard(asset.SourcePath); err != nil {
		a.Toast("复制图片失败：" + err.Error())
		return
	}
	a.Toast("已复制图片到剪贴板：" + asset.Name)
}

func (a *AppState) RevealPrimaryInFinder() {
	asset, _ := a.PrimaryAsset()
	if asset == nil {
		return
	}
	_ = darwin.RevealInFinder(asset.SourcePath)
}

func (a *AppState) QuickLookPrimary() {
	asset, _ := a.PrimaryAsset()
	if asset == nil {
		return
	}
	_ = darwin.OpenQuickLook(asset.SourcePath)
}

func (a *AppState) ShareSelected() {
	paths := a.SelectedFilePaths()
	if len(paths) == 0 {
		return
	}
	go func() {
		if err := mygo.Share(mygo.ShareOptions{Files: paths}); err != nil && a.ctx != nil {
			a.ctx.Post(func() { a.Toast("系统分享失败：" + err.Error()) })
		}
	}()
}

func (a *AppState) RevealLibraryInFinder() {
	if a.catalog == nil {
		return
	}
	_ = darwin.RevealInFinder(a.catalog.Root)
}

func (a *AppState) RevealFolderInFinder(folderSlash string) {
	if a.catalog == nil {
		return
	}
	if folderSlash == "" || folderSlash == "/" {
		_ = darwin.RevealInFinder(a.catalog.Root)
		return
	}
	abs := filepath.Join(a.catalog.Root, filepath.FromSlash(strings.TrimPrefix(folderSlash, "/")))
	_ = darwin.RevealInFinder(abs)
}

func (a *AppState) AdjustThumbSize(delta float64) {
	next := a.tileSize.Peek() + delta
	if next < 90 {
		next = 90
	}
	if next > 240 {
		next = 240
	}
	a.tileSize.Set(next)
	a.ScheduleSavePrefs()
}

func (a *AppState) TrashSelected() {
	if a.catalog == nil {
		return
	}
	idxs := a.SelectedCatalogIndices()
	if len(idxs) == 0 {
		return
	}
	created, err := a.catalog.MoveToTrash(idxs)
	if err != nil {
		a.Toast("移入回收站失败：" + err.Error())
		return
	}
	a.ClearSelection()
	a.refreshTrash()
	a.RecomputeFilter()
	a.libraryRev.Update(func(v uint64) uint64 { return v + 1 })
	a.saveCatalog(a.catalog)
	a.Toast(fmt.Sprintf("已移入回收站 %d 个素材", len(created)))
}

func (a *AppState) refreshTrash() {
	if a.catalog == nil {
		a.trashItems = nil
		return
	}
	items, err := protocol.ReadTrash(a.catalog.Root)
	if err != nil {
		a.Toast("读取回收站失败：" + err.Error())
	}
	a.trashItems = items
	a.trashContents.Update(func(i int) int { return i + 1 })
	clear(a.trashSelected)
	a.trashRev.Update(func(v uint64) uint64 { return v + 1 })
}

func (a *AppState) RestoreTrashItem(id string) { a.restoreItems([]string{id}) }
func (a *AppState) restoreItems(ids []string) {
	if a.catalog == nil || len(ids) == 0 {
		return
	}
	n, err := a.catalog.RestoreFromTrash(ids)
	if err != nil {
		a.Toast("还原失败：" + err.Error())
		return
	}
	a.refreshTrash()
	a.RecomputeFilter()
	a.libraryRev.Update(func(v uint64) uint64 { return v + 1 })
	a.saveCatalog(a.catalog)
	a.autoThumbnails()
	a.Toast(fmt.Sprintf("已还原 %d 个素材", n))
}

func (a *AppState) EmptyTrash() {
	if a.catalog == nil {
		return
	}
	if err := a.catalog.EmptyTrash(); err != nil {
		a.Toast("清空回收站失败：" + err.Error())
		return
	}
	a.refreshTrash()
	a.Toast("已清空回收站")
}

func (a *AppState) OpenCollectForFiles(paths []string) {
	if !a.collector.Peek() || a.activeModal.Peek() != ModalNone || a.catalog == nil {
		return
	}
	valid := make([]string, 0, len(paths))
	for _, p := range paths {
		if _, ok := protocol.KindFromExt(p); ok {
			valid = append(valid, p)
		}
	}
	if len(valid) == 0 {
		a.Toast("拖入的文件中没有支持的图片格式")
		return
	}
	a.collectDraft = CollectDraft{
		FilePaths: valid,
		Title:     fmt.Sprintf("%d 个外部图片文件", len(valid)),
	}
	a.beginCollect()
}

func (a *AppState) PasteFromClipboard() {
	if !a.collector.Peek() || a.activeModal.Peek() != ModalNone || (a.ctx != nil && a.ctx.FocusTakesText()) {
		return
	}
	if a.catalog == nil {
		return
	}
	if payload, err := mygo.Clipboard.Read(collectFormats...); err == nil && a.acceptData(payload) {
		return
	}
	data, name, ok := darwin.ReadClipboardImage()
	if !ok || len(data) == 0 {
		a.Toast("剪贴板中没有图片")
		return
	}
	a.collectDraft = CollectDraft{
		ImageBytes: data,
		Title:      name,
	}
	a.beginCollect()
}

func (a *AppState) ConfirmCollect(destFolder string) {
	if a.catalog == nil {
		return
	}
	if destFolder == "" {
		destFolder = "/Inbox"
	}
	if a.collectBusy.Peek() {
		return
	}
	prevCount := len(a.catalog.Assets)
	if len(a.collectDraft.FilePaths) > 0 {
		added, err := a.catalog.CollectFiles(a.collectDraft.FilePaths, destFolder)
		if err != nil {
			a.Toast("收藏失败：" + err.Error())
			return
		}
		if added == 0 {
			a.Toast("目标目录已存在相同图片")
		} else {
			a.Toast(fmt.Sprintf("已收藏 %d 张图片到 %s", added, destFolder))
		}
	} else if len(a.collectDraft.ImageBytes) > 0 {
		if _, err := a.catalog.CollectImageBytes(a.collectDraft.ImageBytes, a.collectDraft.Title, a.collectDraft.SourceURL, destFolder); err != nil {
			a.Toast("收藏剪贴板图片失败：" + err.Error())
			return
		}
		if len(a.catalog.Assets) == prevCount {
			a.Toast("目标目录已存在相同图片")
		} else {
			a.Toast("已收藏剪贴板图片到 " + destFolder)
		}
	}
	a.activeModal.Set(ModalNone)
	a.prefs.LastCollectFolder = destFolder
	a.collectDraft = CollectDraft{}
	a.saveCatalog(a.catalog)
	a.autoThumbnails()
	a.RecomputeFilter()
	a.libraryRev.Update(func(v uint64) uint64 { return v + 1 })
	a.ScheduleSavePrefs()
}

func (a *AppState) ReorderFolder(folderPath string, delta int) {
	if a.catalog == nil || folderPath == "/" {
		return
	}
	order := make([]string, 0, len(a.catalog.Folders))
	for _, f := range a.catalog.Folders {
		if f.Path != "/" {
			order = append(order, f.Path)
		}
	}
	pos := slices.Index(order, folderPath)
	next := pos + delta
	if pos < 0 || next < 0 || next >= len(order) {
		return
	}
	order = slices.Insert(slices.Delete(order, pos, pos+1), next, folderPath)
	if err := a.catalog.SaveFolderOrder(order); err != nil {
		a.Toast(err.Error())
		return
	}
	a.libraryRev.Update(func(v uint64) uint64 { return v + 1 })
}

func (a *AppState) OpenSettings() {
	clear(a.checkedFolders)
	a.sortOpen.Set(false)
	a.filterOpen.Set(false)
	a.libraryMenuOpen.Set(false)
	a.refreshCacheStats(true)
	a.activeModal.Set(ModalSettings)
}

func (a *AppState) SetViewMode(mode ViewMode) {
	a.viewMode.Set(mode)
	a.ScheduleSavePrefs()
}

func (a *AppState) ToggleShowCaptions() {
	a.showCaptions.Update(func(v bool) bool { return !v })
	a.ScheduleSavePrefs()
}

func (a *AppState) ToggleSidebar() {
	a.sidebarOpen.Update(func(v bool) bool { return !v })
	if !a.sidebarOpen.Peek() {
		a.libraryMenuOpen.Set(false)
	}
}

func (a *AppState) EffectiveSidebarWidth() float32 {
	if !a.sidebarOpen.Get() {
		return 0
	}
	return float32(a.sidebarWidth.Get()) + 5
}

func (a *AppState) ToggleInspector() {
	a.inspectorOpen.Update(func(v bool) bool { return !v })
	a.ScheduleSavePrefs()
}

func (a *AppState) CopyHexColor(hex string) {
	mygo.Clipboard.WriteText(hex)
	a.Toast("已复制色值 " + hex)
}

func (a *AppState) FilterByColorSwatch(sw protocol.ColorSwatch) {
	hex := fmt.Sprintf("#%02X%02X%02X", sw.R, sw.G, sw.B)
	a.customColorLab = library.RGBToOKLab(sw.R, sw.G, sw.B)
	a.colorIndex.Set(-1)
	a.customColorHex.Set(hex)
	a.navSection.Set(NavLibrary)
	if a.lightbox.IsOpen() {
		a.lightbox.Close()
	}
	a.Toast("已按主色 " + hex + " 筛选相似素材")
}

func (a *AppState) ClearColorFilter() {
	a.colorIndex.Set(-1)
	a.customColorHex.Set("")
}

func (a *AppState) ClearAllFilters() {
	a.navSection.Set(NavLibrary)
	a.activeTag.Set("")
	a.activeKind.Set("")
	a.thumbFilter.Set(ThumbFilterAll)
	a.colorIndex.Set(-1)
	a.customColorHex.Set("")
	a.searchQuery.Set("")
}
