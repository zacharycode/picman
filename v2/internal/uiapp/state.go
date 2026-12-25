package uiapp

import (
	"context"
	"errors"
	"fmt"
	"log"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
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
	NavUntagged  NavSection = "untagged"
	NavPending   NavSection = "pending"
	NavTrash     NavSection = "trash"
	// NavDuplicates lists groups of identical or visually similar images.
	NavDuplicates NavSection = "duplicates"
)

type ThumbFilterState string

const (
	ThumbFilterAll       ThumbFilterState = "all"
	ThumbFilterGenerated ThumbFilterState = "generated"
	ThumbFilterPending   ThumbFilterState = "pending"
)

type ActiveModal string

const (
	ModalNone           ActiveModal = ""
	ModalSettings       ActiveModal = "settings"
	ModalBatch          ActiveModal = "batch"
	ModalMove           ActiveModal = "move"
	ModalRename         ActiveModal = "rename"
	ModalNewFolder      ActiveModal = "new_folder"
	ModalRenameDir      ActiveModal = "rename_folder"
	ModalCollect        ActiveModal = "collect"
	ModalOCR            ActiveModal = "ocr"
	ModalJobReport      ActiveModal = "job_report"
	ModalSmartFolder    ActiveModal = "smart_folder"
	ModalExport         ActiveModal = "export"
	ModalCompress       ActiveModal = "compress"
	ModalCompressReport ActiveModal = "compress_report"
	ModalRecordAccess   ActiveModal = "record_access"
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
	textIndexState
	sharedIndexState
	bridgeState
	recorderState
	externalState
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
	extDone        chan struct{} // closed once the plugin is written at start
	prefsTimer     *time.Timer
	scanSeq        uint64

	// Reactive UI signals
	libraryRev   *ui.Signal[uint64]
	filterRev    *ui.Signal[uint64]
	selectionRev *ui.Signal[uint64]
	texRev       *ui.Signal[uint64]
	trashRev     *ui.Signal[uint64]

	navSection     *ui.Signal[NavSection]
	activeFolder   *ui.Signal[string]
	activeTag      *ui.Signal[string]
	activeKind     *ui.Signal[protocol.AssetKind]
	thumbFilter    *ui.Signal[ThumbFilterState]
	searchQuery    *ui.Signal[string]
	minRating      *ui.Signal[int]
	smartFolders   []protocol.SmartFolder
	smartRev       *ui.Signal[int]
	smartEditID    string
	hoverSeq       int // sidebar hover-prefetch generation
	exportFormat   *ui.Signal[string]
	exportResize   *ui.Signal[bool]
	exportMaxEdge  *ui.Signal[float64]
	exportQuality  *ui.Signal[float64]
	lastExportDir  string
	compress       *compressState
	dupGroups      []imaging.DupGroup
	dupCatalog     *library.Catalog
	dupEpoch       uint64
	dupMissing     int
	dupRunning     *ui.Signal[bool]
	dupRev         *ui.Signal[int]
	dupCancel      atomic.Bool
	searchCancel   func()
	sortOrder      []int
	sortOrderCat   *library.Catalog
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
	settingsTab      *ui.Signal[string] // "general" | "library" | "record" | "extension" | "about"
	paletteOpen      *ui.Signal[bool]
	paletteQuery     *ui.Signal[string]
	paletteIdx       *ui.Signal[int]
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
	jobProgress  *ui.Signal[string]
	jobCancel    atomic.Bool
	// Last rotate/batch report, shown by ModalJobReport.
	jobReportTitle string
	jobReportDone  int
	jobFailures    []jobFailure
	tagDraft       *ui.Signal[string]
	noteDraft      *ui.Signal[string]
	noteAssetID    string
	statusMsg      *ui.Signal[string]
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
	case "rating":
		sf = library.SortRating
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
		minRating:        ui.NewSignal(0),
		smartRev:         ui.NewSignal(0),
		exportFormat:     ui.NewSignal("原格式"),
		compress:         newCompressState(),
		dupRunning:       ui.NewSignal(false),
		dupRev:           ui.NewSignal(0),
		exportResize:     ui.NewSignal(false),
		exportMaxEdge:    ui.NewSignal(2048.0),
		exportQuality:    ui.NewSignal(85.0),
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
		paletteOpen:      ui.NewSignal(false),
		paletteQuery:     ui.NewSignal(""),
		paletteIdx:       ui.NewSignal(0),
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
		jobProgress:      ui.NewSignal(""),
		tagDraft:         ui.NewSignal(""),
		noteDraft:        ui.NewSignal(""),
		statusMsg:        ui.NewSignal(""),
	}

	a.initWorkspace(prefErr)
	a.initTextIndex()
	a.initRecorder()
	a.initExternal()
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
			a.ToastError("载入示例库", err)
		}
	}
}
func (a *AppState) AttachWindow(w *mygo.Window) {
	a.window = w
}

func (a *AppState) Close() {
	if a.extDone != nil {
		<-a.extDone
	}
	a.closeTextIndex()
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
	def, byFolder := a.views().saved()
	a.prefs.ViewMode = string(def)
	a.prefs.FolderViews = byFolder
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
	case library.SortRating:
		a.prefs.SortField = "rating"
	default:
		a.prefs.SortField = "name"
	}
	if a.sortDesc.Peek() {
		a.prefs.SortDir = "desc"
	} else {
		a.prefs.SortDir = "asc"
	}
	if a.catalog != nil && !a.isSample() && !a.isExternal() {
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
	if a.externalOn != "" && abs != a.externalOn {
		a.externalOn = "" // another library replaces the external folder
		a.homeCat = nil
	}
	// Fast path: restore JSONL snapshot first if present
	cat, usedSnapshot := library.LoadFromSnapshot(abs)
	if !usedSnapshot || abs == a.sampleRoot() {
		usedSnapshot = false
		scanned, err := library.ScanDirectory(abs)
		if err != nil {
			a.ToastError("打开资源库", err)
			return
		}
		cat = scanned
		if abs != a.sampleRoot() {
			a.saveCatalog(cat)
		}
	}
	if settings, err := protocol.ReadLibrarySettings(abs); err == nil {
		cat.ApplyPinnedFolders(settings.PinnedFolders)
		if len(settings.FolderOrder) > 0 {
			cat.ApplyFolderOrder(settings.FolderOrder)
		}
	}
	if a.watchCancel != nil {
		a.watchCancel()
		a.watchCancel = nil
	}
	a.resetWorkspace()
	a.ClearSelection()
	a.scanSeq++
	seq := a.scanSeq

	if a.sharedPending { // the previous library still owes its shared index
		a.sharedPending = false
		if write := a.sharedIndexWrite(); write != nil {
			a.saveWrites.Go(write)
		}
	}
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
	a.minRating.Set(0)
	if abs != a.externalOn {
		a.loadSmartFolders()
	}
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
		go func(targetRoot string, mySeq, epoch uint64) {
			fresh, err := library.ScanDirectory(targetRoot)
			if err != nil {
				return
			}
			// Preserve discovered thumbnails & palettes from snapshot where still valid
			a.mergeAndApplyFreshScan(fresh, mySeq, epoch)
		}(abs, seq, a.saveSeq)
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
	stop, err := library.StartWatcher(watchCtx, abs, func(ch library.WatchChange) {
		if a.ctx == nil || watchCtx.Err() != nil {
			return
		}
		a.ctx.Post(func() {
			if a.catalog == nil || a.catalog.Root != abs {
				return
			}
			if ch.Settings {
				a.reloadLibrarySettings()
			}
			switch ch.Kind {
			case library.WatchAssetsChanged:
				a.reconcileFolders(ch.Folders)
			case library.WatchEverything:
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

func (a *AppState) reloadLibrarySettings() {
	settings, err := protocol.ReadLibrarySettings(a.catalog.Root)
	if err != nil {
		return
	}
	a.catalog.ApplyPinnedFolders(settings.PinnedFolders)
	a.catalog.ApplyFolderOrder(settings.FolderOrder)
	a.smartFolders = settings.SmartFolders
	a.smartRev.Update(func(v int) int { return v + 1 })
	a.libraryRev.Update(func(v uint64) uint64 { return v + 1 })
}

// reconcileFolders lists only the directories the watcher hinted at, off the UI
// thread, and applies the difference. Picman's own writes produce no difference,
// so editing tags or favorites no longer triggers any rescan work.
func (a *AppState) reconcileFolders(folders []string) {
	if a.catalog == nil || len(folders) == 0 || a.ctx == nil {
		return
	}
	root := a.catalog.Root
	known := a.catalog.KnownFolders()
	seq := a.scanSeq
	go func() {
		fs := library.ScanFolders(root, folders, known)
		a.ctx.Post(func() {
			if seq != a.scanSeq || a.catalog == nil || a.catalog.Root != root || a.batchRunning.Peek() {
				return
			}
			changed, contentChanged := a.catalog.ApplyFolderScan(fs)
			if !changed {
				return
			}
			for _, id := range contentChanged {
				a.texCache.Invalidate(id)
				delete(a.failures, id)
			}
			if len(contentChanged) > 0 {
				a.lightbox.ClearCache()
			}
			a.invalidateSortCache()
			a.RecomputeFilter()
			a.libraryRev.Update(func(v uint64) uint64 { return v + 1 })
			a.refreshTrash()
			a.saveCatalog(a.catalog)
			a.afterScan()
		})
	}()
}

// mergeAndApplyFreshScan applies a full background scan. Unchanged content is a no-op.
// Otherwise thumbnails, sizes and palettes are carried over off the UI thread, and the
// result is applied only if the catalog was not edited meanwhile (else it rescans).
// mergeAndApplyFreshScan replaces the catalog with a scan taken from disk. editEpoch is
// a.saveSeq when the scan started: if anything was saved since (a tag added while the
// scan ran, say), the scan predates that edit and is redone rather than applied.
func (a *AppState) mergeAndApplyFreshScan(fresh *library.Catalog, expectedSeq, editEpoch uint64) {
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
		if a.catalog.SameContent(fresh) {
			a.indexBusy.Set(false)
			return
		}
		if a.saveSeq != editEpoch {
			a.RescanCurrentLibrary()
			return
		}
		old := slices.Clone(a.catalog.Assets)
		root := fresh.Root
		go func() {
			pack := protocol.OpenThumbPack(root)
			changed := library.CarryOver(fresh, old, func(path string) bool {
				if key, isPack := protocol.ParsePackThumbURI(path); isPack {
					return pack.Has(key)
				}
				_, err := os.Stat(path)
				return err == nil
			})
			if settings, err := protocol.ReadLibrarySettings(root); err == nil {
				fresh.ApplyPinnedFolders(settings.PinnedFolders)
				if len(settings.FolderOrder) > 0 {
					fresh.ApplyFolderOrder(settings.FolderOrder)
				}
			}
			a.ctx.Post(func() {
				if expectedSeq != 0 && a.scanSeq != expectedSeq {
					return
				}
				if a.catalog == nil || a.catalog.Root != root {
					return
				}
				if a.saveSeq != editEpoch || a.batchRunning.Peek() {
					// The catalog changed while we merged; the scan may be stale.
					a.RescanCurrentLibrary()
					return
				}
				for _, id := range changed {
					a.texCache.Invalidate(id)
					delete(a.failures, id)
				}
				a.catalog = fresh
				a.invalidateSortCache()
				a.RecomputeFilter()
				a.libraryRev.Update(func(v uint64) uint64 { return v + 1 })
				a.refreshTrash()
				a.saveCatalog(fresh)
				a.afterScan()
			})
		}()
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
	epoch := a.saveSeq
	go func() {
		fresh, err := library.ScanDirectory(root)
		if err != nil {
			a.ctx.Post(func() {
				if seq == a.scanSeq {
					a.indexBusy.Set(false)
					a.ToastError("重新扫描资源库", err)
				}
			})
			return
		}
		a.mergeAndApplyFreshScan(fresh, seq, epoch)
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

// invalidateSortCache forces the next RecomputeFilter to build its sort order anew.
func (a *AppState) invalidateSortCache() {
	a.sortOrderCat = nil
}

// filterQuery builds the gallery filter for a place (section, folder, tag)
// with the current search, kind, color and rating filters. RecomputeFilter
// uses it for the active place, hover prefetch for the place under the pointer.
func (a *AppState) filterQuery(nav NavSection, folder, tag string) library.FilterQuery {
	q := library.FilterQuery{
		Folder:        folder,
		Tag:           tag,
		Kind:          a.activeKind.Peek(),
		FavoritesOnly: nav == NavFavorites,
		UntaggedOnly:  nav == NavUntagged,
		Query:         a.searchQuery.Peek(),
		Text:          a.textIndex,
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

	q.MinRating = uint8(a.minRating.Peek())
	return q
}

func (a *AppState) RecomputeFilter() {
	if a.catalog == nil {
		a.visibleIdx = nil
		a.filterRev.Update(func(v uint64) uint64 { return v + 1 })
		return
	}
	start := time.Now()

	if a.navSection.Peek() == NavDuplicates {
		selected, primary := a.selectionIDs()
		a.visibleIdx = append(a.visibleIdx[:0], a.duplicateOrder()...)
		a.remapSelection(selected, primary)
		a.filterMs.Set(float64(time.Since(start).Microseconds()) / 1000.0)
		a.filterRev.Update(func(v uint64) uint64 { return v + 1 })
		if a.primaryVis.Peek() >= len(a.visibleIdx) {
			a.ClearSelection()
		}
		return
	}

	q := a.filterQuery(a.navSection.Peek(), a.activeFolder.Peek(), a.activeTag.Peek())

	selected, primary := a.selectionIDs()
	// Walk a cached sort instead of sorting every result: verifying that the cached
	// order is still sorted is one linear pass, so typing in search never re-sorts.
	if a.sortOrderCat != a.catalog {
		a.sortOrder = a.sortOrder[:0]
		a.sortOrderCat = a.catalog
	}
	a.sortOrder, _ = a.catalog.SortedOrder(a.sortOrder, a.sortField.Peek(), a.sortDesc.Peek())
	filtered := a.catalog.FilterOrdered(q, a.sortOrder, a.visibleIdx[:0])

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
	filtered = a.applyStorageView(filtered)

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
	if _, err := a.catalog.SetFavoriteBatch(idxs, wantFav); err != nil {
		a.ToastError("收藏", err)
		a.libraryRev.Update(func(v uint64) uint64 { return v + 1 })
		return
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
	if _, err := a.catalog.AddTagBatch(idxs, clean); err != nil {
		a.ToastError("添加标签", err)
		a.libraryRev.Update(func(v uint64) uint64 { return v + 1 })
		return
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
		a.ToastError("移除标签", err)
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
		a.ToastError("保存备注", err)
		return
	}
	a.saveCatalog(a.catalog)
	a.Toast("备注已保存")
}

// CopyPrimaryToClipboard copies the original files of the selection.
func (a *AppState) CopyPrimaryToClipboard() {
	a.copyOriginals()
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
			a.ctx.Post(func() { a.ToastError("系统分享", err) })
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
	a.trashWithUndo(idxs)
}

func (a *AppState) refreshTrash() {
	if a.catalog == nil {
		a.trashItems = nil
		return
	}
	items, err := protocol.ReadTrash(a.catalog.Root)
	if err != nil {
		a.ToastError("读取回收站", err)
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
		a.ToastError("还原", err)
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
		a.ToastError("清空回收站", err)
		return
	}
	a.refreshTrash()
	a.Toast("已清空回收站")
}

func (a *AppState) OpenCollectForFiles(paths []string) {
	if !a.collector.Peek() || a.activeModal.Peek() != ModalNone || a.catalog == nil || a.draggingOwn() {
		return
	}
	valid := supportedImages(paths)
	if len(valid) == 0 {
		a.Toast("拖入的文件中没有支持的图片格式")
		return
	}
	a.collectDraft = filesDraft(valid)
	a.beginCollect()
}

// The clipboard readers, swapped in tests so the user's clipboard is left alone.
var (
	clipboardFiles       = darwin.ReadClipboardFiles
	clipboardImage       = darwin.ReadClipboardImage
	clipboardHasPromises = darwin.ClipboardHasPromises
	clipboardPromises    = darwin.ReceiveClipboardPromises
)

// promiseTimeout is how long a paste waits for promised files, which a
// remote-desktop app may first fetch from the other machine.
const promiseTimeout = 3 * time.Minute

func existingFiles(paths []string) []string {
	out := paths[:0:0]
	for _, p := range paths {
		if _, err := os.Stat(p); err == nil {
			out = append(out, p)
		}
	}
	return out
}

// pastePromised receives the files the clipboard promises (copied in a
// remote-desktop app) into a scratch folder, off the main thread, then
// pastes them as files copied in Finder.
func (a *AppState) pastePromised() {
	folder, cat := a.pasteFolder(), a.catalog // where the paste was asked for
	dest, err := os.MkdirTemp("", "picman-paste-")
	if err != nil {
		a.ToastError("粘贴", err)
		return
	}
	a.Toast("正在接收复制的文件…")
	finish := func(paths []string, err error) {
		if a.catalog != cat {
			os.RemoveAll(dest)
			return
		}
		if err != nil || len(paths) == 0 {
			os.RemoveAll(dest)
			if err == nil {
				err = errors.New("复制文件的应用没有提供文件")
			}
			log.Printf("paste: promised files not received: %v (types %q)", err, darwin.ClipboardTypes())
			a.ToastError("接收复制的文件", err)
			return
		}
		valid := supportedImages(paths)
		if len(valid) == 0 {
			os.RemoveAll(dest)
			a.Toast("复制的文件中没有支持的图片格式")
			return
		}
		a.collectDraft = filesDraft(valid)
		if folder != "" {
			a.storeDraft(folder, "粘贴")
			os.RemoveAll(dest)
			return
		}
		if a.activeModal.Peek() != ModalNone {
			os.RemoveAll(dest)
			a.collectDraft = CollectDraft{}
			return
		}
		a.beginCollect() // the scratch copies stay for the dialog; the system clears them
	}
	if a.ctx == nil {
		finish(clipboardPromises(dest, promiseTimeout))
		return
	}
	ctx := a.ctx
	go func() {
		paths, err := clipboardPromises(dest, promiseTimeout)
		ctx.Post(func() { finish(paths, err) })
	}()
}

func supportedImages(paths []string) []string {
	valid := make([]string, 0, len(paths))
	for _, p := range paths {
		if _, ok := protocol.KindFromExt(p); ok {
			valid = append(valid, p)
		}
	}
	return valid
}

func filesDraft(paths []string) CollectDraft {
	return CollectDraft{FilePaths: paths, Title: fmt.Sprintf("%d 个外部图片文件", len(paths))}
}

// pasteFolder is the folder the grid shows, where a paste lands as it does
// in Finder; "" when the grid shows no single folder (all images, favorites,
// tags…), where a paste asks for the folder.
func (a *AppState) pasteFolder() string {
	if a.catalog == nil || a.navSection.Peek() != NavLibrary {
		return ""
	}
	f := a.activeFolder.Peek()
	if f == "/" {
		if a.isExternal() {
			return "/"
		}
		return ""
	}
	for _, n := range a.catalog.Folders {
		if n.Path == f {
			return f
		}
	}
	return ""
}

func (a *AppState) PasteFromClipboard() {
	if !a.collector.Peek() || a.activeModal.Peek() != ModalNone || (a.ctx != nil && a.ctx.FocusTakesText()) {
		return
	}
	if a.catalog == nil {
		return
	}
	log.Printf("paste: clipboard types %q", darwin.ClipboardTypes())
	// Files copied in Finder (or in Picman) come first: they are what
	// Finder's own Paste would copy. Files a remote-desktop app copied are
	// promises, written only when asked; their preview image is not them.
	var draft CollectDraft
	if files := existingFiles(clipboardFiles()); len(files) > 0 {
		valid := supportedImages(files)
		if len(valid) == 0 {
			a.Toast("剪贴板中的文件没有支持的图片格式")
			return
		}
		draft = filesDraft(valid)
	} else if clipboardHasPromises() {
		a.pastePromised()
		return
	} else if data, name, ok := clipboardImage(); ok && len(data) > 0 {
		draft = CollectDraft{ImageBytes: data, Title: name}
	} else {
		if payload, err := mygo.Clipboard.Read(collectFormats...); err == nil && a.acceptData(payload) {
			return // a link or page image: the dialog fetches it
		}
		log.Printf("paste: nothing usable on the clipboard, types %q", darwin.ClipboardTypes())
		a.Toast("剪贴板中没有图片")
		return
	}
	a.collectDraft = draft
	if folder := a.pasteFolder(); folder != "" {
		a.storeDraft(folder, "粘贴")
		return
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
	if !a.storeDraft(destFolder, "收藏") {
		return
	}
	a.activeModal.Set(ModalNone)
	a.prefs.LastCollectFolder = destFolder
	a.ScheduleSavePrefs()
}

// storeDraft copies the collect draft into destFolder; verb ("收藏",
// "粘贴") words the toast. It reports whether the draft was stored.
func (a *AppState) storeDraft(destFolder, verb string) bool {
	prevCount := len(a.catalog.Assets)
	if len(a.collectDraft.FilePaths) > 0 {
		added, err := a.catalog.CollectFiles(a.collectDraft.FilePaths, destFolder)
		if err != nil {
			a.ToastError(verb, err)
			return false
		}
		if added == 0 {
			a.Toast("目标目录已存在相同图片")
		} else {
			a.Toast(fmt.Sprintf("已%s %d 张图片到 %s", verb, added, destFolder))
		}
	} else if len(a.collectDraft.ImageBytes) > 0 {
		if _, err := a.catalog.CollectImageBytes(a.collectDraft.ImageBytes, a.collectDraft.Title, a.collectDraft.SourceURL, destFolder); err != nil {
			a.ToastError(verb+"剪贴板图片", err)
			return false
		}
		if len(a.catalog.Assets) == prevCount {
			a.Toast("目标目录已存在相同图片")
		} else {
			a.Toast("已" + verb + "剪贴板图片到 " + destFolder)
		}
	}
	a.collectDraft = CollectDraft{}
	a.saveCatalog(a.catalog)
	a.autoThumbnails()
	a.RecomputeFilter()
	a.libraryRev.Update(func(v uint64) uint64 { return v + 1 })
	return true
}

func (a *AppState) ReorderFolder(folderPath string, delta int) {
	cat := a.libCat()
	if cat == nil || folderPath == "/" {
		return
	}
	order := make([]string, 0, len(cat.Folders))
	for _, f := range cat.Folders {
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
	if err := cat.SaveFolderOrder(order); err != nil {
		a.ToastError("保存文件夹顺序", err)
		return
	}
	a.libraryRev.Update(func(v uint64) uint64 { return v + 1 })
}

func (a *AppState) TogglePinFolder(folderPath string) {
	if a.catalog == nil || folderPath == "" || folderPath == "/" {
		return
	}
	pinned, err := a.catalog.TogglePinFolder(folderPath)
	if err != nil {
		a.ToastError("置顶", err)
		return
	}
	a.libraryRev.Update(func(v uint64) uint64 { return v + 1 })
	if pinned {
		a.Toast("已置顶文件夹：" + filepath.Base(folderPath))
	} else {
		a.Toast("已取消置顶：" + filepath.Base(folderPath))
	}
}

func (a *AppState) OpenSettings() {
	clear(a.checkedFolders)
	a.sortOpen.Set(false)
	a.filterOpen.Set(false)
	a.libraryMenuOpen.Set(false)
	a.refreshCacheStats(true)
	a.activeModal.Set(ModalSettings)
}

// SetViewMode shows the current folder in mode, which it keeps.
func (a *AppState) SetViewMode(mode ViewMode) {
	a.viewMode.Set(mode)
	a.views().set(a.viewKey(), mode)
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
	a.minRating.Set(0)
	a.activeTag.Set("")
	a.activeKind.Set("")
	a.thumbFilter.Set(ThumbFilterAll)
	a.colorIndex.Set(-1)
	a.customColorHex.Set("")
	a.searchQuery.Set("")
}

// assetDragPayload is the in-app typed drag value carried from Gallery tiles to Sidebar drop targets.
type assetDragPayload struct {
	IDs []string
}

func (a *AppState) SelectedAssetIDs() []string {
	idxs := a.SelectedCatalogIndices()
	if len(idxs) == 0 || a.catalog == nil {
		return nil
	}
	out := make([]string, 0, len(idxs))
	for _, idx := range idxs {
		if idx >= 0 && idx < len(a.catalog.Assets) {
			out = append(out, a.catalog.Assets[idx].ID)
		}
	}
	return out
}

func (a *AppState) indicesForIDs(ids []string) []int {
	if a.catalog == nil || len(ids) == 0 {
		return nil
	}
	seen := make(map[int]struct{}, len(ids))
	out := make([]int, 0, len(ids))
	for _, id := range ids {
		if idx := a.catalog.FindIndexByID(id); idx >= 0 {
			if _, dup := seen[idx]; !dup {
				seen[idx] = struct{}{}
				out = append(out, idx)
			}
		}
	}
	return out
}

func (a *AppState) MoveAssetIDsToFolder(ids []string, destFolder string) {
	if a.catalog == nil {
		return
	}
	idxs := a.indicesForIDs(ids)
	if len(idxs) == 0 {
		return
	}
	if destFolder == "" {
		destFolder = "/"
	}
	moved, err := a.catalog.MoveAssets(idxs, destFolder)
	if err != nil {
		a.ToastError("移动", err)
		return
	}
	if moved == 0 {
		a.Toast("素材已在目标文件夹中")
		return
	}
	a.ClearSelection()
	a.RecomputeFilter()
	a.libraryRev.Update(func(v uint64) uint64 { return v + 1 })
	a.saveCatalog(a.catalog)
	a.autoThumbnails()
	label := destFolder
	if label == "/" {
		label = "根目录"
	} else {
		label = filepath.Base(destFolder)
	}
	a.Toast(fmt.Sprintf("已移动 %d 个素材到 %s", moved, label))
}

func (a *AppState) AddTagToAssetIDs(ids []string, tag string) {
	clean := strings.TrimSpace(tag)
	if clean == "" || a.catalog == nil {
		return
	}
	idxs := a.indicesForIDs(ids)
	if len(idxs) == 0 {
		return
	}
	if _, err := a.catalog.AddTagBatch(idxs, clean); err != nil {
		a.ToastError("添加标签", err)
		a.libraryRev.Update(func(v uint64) uint64 { return v + 1 })
		return
	}
	a.saveCatalog(a.catalog)
	a.RecomputeFilter()
	a.libraryRev.Update(func(v uint64) uint64 { return v + 1 })
	a.selectionRev.Update(func(v uint64) uint64 { return v + 1 })
	a.Toast(fmt.Sprintf("已为 %d 个素材添加标签「%s」", len(idxs), clean))
}

func (a *AppState) RemoveTagFromSelected(tag string) {
	if a.catalog == nil {
		return
	}
	idxs := a.SelectedCatalogIndices()
	if len(idxs) == 0 {
		return
	}
	if _, err := a.catalog.RemoveTagBatch(idxs, tag); err != nil {
		a.ToastError("移除标签", err)
		a.libraryRev.Update(func(v uint64) uint64 { return v + 1 })
		return
	}
	a.saveCatalog(a.catalog)
	a.RecomputeFilter()
	a.libraryRev.Update(func(v uint64) uint64 { return v + 1 })
	a.selectionRev.Update(func(v uint64) uint64 { return v + 1 })
}

func (a *AppState) SetFavoriteByIDs(ids []string, fav bool) {
	if a.catalog == nil {
		return
	}
	idxs := a.indicesForIDs(ids)
	if len(idxs) == 0 {
		return
	}
	if _, err := a.catalog.SetFavoriteBatch(idxs, fav); err != nil {
		a.ToastError("收藏", err)
		a.libraryRev.Update(func(v uint64) uint64 { return v + 1 })
		return
	}
	a.RecomputeFilter()
	a.libraryRev.Update(func(v uint64) uint64 { return v + 1 })
	a.selectionRev.Update(func(v uint64) uint64 { return v + 1 })
	a.saveCatalog(a.catalog)
	if fav {
		a.Toast(fmt.Sprintf("已收藏 %d 个素材", len(idxs)))
	} else {
		a.Toast(fmt.Sprintf("已取消收藏 %d 个素材", len(idxs)))
	}
}

func (a *AppState) TrashAssetIDs(ids []string) {
	if a.catalog == nil {
		return
	}
	idxs := a.indicesForIDs(ids)
	if len(idxs) == 0 {
		return
	}
	a.trashWithUndo(idxs)
}

func (a *AppState) CollectFilesDirectToFolder(paths []string, destFolder string) {
	if a.catalog == nil || len(paths) == 0 {
		return
	}
	valid := make([]string, 0, len(paths))
	for _, p := range paths {
		if _, ok := protocol.KindFromExt(p); ok {
			valid = append(valid, p)
		}
	}
	if len(valid) == 0 {
		return
	}
	added, err := a.catalog.CollectFiles(valid, destFolder)
	if err != nil {
		a.ToastError("导入", err)
		return
	}
	if added > 0 {
		a.saveCatalog(a.catalog)
		a.autoThumbnails()
		a.RecomputeFilter()
		a.libraryRev.Update(func(v uint64) uint64 { return v + 1 })
		a.Toast(fmt.Sprintf("已导入 %d 张图片到 %s", added, filepath.Base(destFolder)))
	} else {
		a.Toast("目标文件夹已存在相同图片")
	}
}
