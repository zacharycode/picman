package uiapp

import (
	"context"
	"github.com/egoist/mygo/ui"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	ModalPrompt ActiveModal = "thumbnailPrompt"
	ModalEmpty  ActiveModal = "emptyTrash"
)

type workspaceState struct {
	advancedFilter                                                   bool
	ocrCancel                                                        context.CancelFunc
	trashContents                                                    *ui.Signal[int]
	collectSeq                                                       uint64
	collectCancel                                                    context.CancelFunc
	collectBusy                                                      *ui.Signal[bool]
	cloudOCR                                                         *ui.Signal[bool]
	prefErr                                                          error
	prefVersion                                                      uint64
	sidebarWidth, inspectorWidth, folderHeight                       *ui.Signal[float64]
	collector                                                        *ui.Signal[bool]
	axis, ocrLanguage, ocrKey, folderQuery, newFolder, updateMessage *ui.Signal[string]
	deleteKey                                                        *ui.Signal[ui.KeyShortcut]
	visibleIDs                                                       []string
	scrollKey                                                        string
	restoring                                                        bool
	scrollDirty                                                      atomic.Bool
	scrollTimerMu                                                    sync.Mutex
	scrollTimer                                                      *time.Timer
	trashSelected, checkedFolders                                    map[string]bool
	folderRev                                                        *ui.Signal[int]
	awaitReconcile                                                   bool
	indexBusy                                                        *ui.Signal[bool]
	metrics                                                          *ui.Signal[cacheMetrics]
	statsSeq                                                         uint64
	saveEpoch                                                        atomic.Uint64
	saveWrites                                                       sync.WaitGroup
	failures                                                         map[string]string
	progress                                                         *ui.Signal[float64]
	saveMu                                                           sync.Mutex
	saveSeq                                                          uint64
	activeJob                                                        *thumbJob
	ocrID                                                            string
	ocrSeq                                                           uint64
	ocrError                                                         *ui.Signal[string]
	ocrUsingCloud                                                    *ui.Signal[bool]
	updateBusy                                                       *ui.Signal[bool]
}

func (a *AppState) initWorkspace(err error) {
	p := a.prefs
	key, e := ui.ParseKeyShortcut(strings.NewReplacer("Meta", "Super", "Control", "Ctrl", "Arrow", "").Replace(p.DeleteShortcut))
	if e != nil {
		key = ui.KeyShortcut{Mods: ui.Cmd, Key: ui.KeyBackspace}
	}
	axis := "左右键"
	if p.SelectionKeyAxis == "vertical" {
		axis = "上下键"
	}
	lang := languageLabels[p.OCRLanguage]
	if lang == "" {
		lang = "简体中文"
	}
	a.workspaceState = workspaceState{
		trashContents: ui.NewSignal(0), collectBusy: ui.NewSignal(false), cloudOCR: ui.NewSignal(p.CloudOCR), prefErr: err, sidebarWidth: ui.NewSignal(max(176, min(p.SidebarWidth, 340))), inspectorWidth: ui.NewSignal(float64(DefaultInspectorW)),
		folderHeight: ui.NewSignal(max(48, min(p.FolderPaneHeight, 700))), collector: ui.NewSignal(p.CollectorEnabled == nil || *p.CollectorEnabled),
		axis: ui.NewSignal(axis), ocrLanguage: ui.NewSignal(lang), ocrKey: ui.NewSignal(p.OCRAPIKey), deleteKey: ui.NewSignal(key),
		folderQuery: ui.NewSignal(""), newFolder: ui.NewSignal(""), updateMessage: ui.NewSignal("从 GitHub Releases 检查 Picman 测试版更新。"), updateBusy: ui.NewSignal(false),
		trashSelected: map[string]bool{}, checkedFolders: map[string]bool{}, folderRev: ui.NewSignal(0), indexBusy: ui.NewSignal(false),
		metrics: ui.NewSignal(cacheMetrics{}), failures: map[string]string{}, progress: ui.NewSignal(0.0), ocrError: ui.NewSignal(""), ocrUsingCloud: ui.NewSignal(false),
	}
	if a.prefs.ScrollPositions == nil {
		a.prefs.ScrollPositions = map[string]float64{}
	}
}

var languageLabels = map[string]string{"chs": "简体中文", "cht": "繁体中文", "eng": "英文", "jpn": "日文", "kor": "韩文"}

func (a *AppState) collectPrefs() {
	p := &a.prefs
	p.SidebarWidth = a.sidebarWidth.Peek()
	p.FolderPaneHeight = a.folderHeight.Peek()
	enabled := a.collector.Peek()
	p.CollectorEnabled = &enabled
	p.SelectionKeyAxis = "horizontal"
	if a.axis.Peek() == "上下键" {
		p.SelectionKeyAxis = "vertical"
	}
	p.DeleteShortcut = strings.NewReplacer("Super", "Meta", "Ctrl", "Control").Replace(a.deleteKey.Peek().Accelerator())
	p.CloudOCR = a.cloudOCR.Peek()
	textIndex := a.textIdxEnabled.Peek()
	p.TextIndexEnabled = &textIndex
	p.OCRAPIKey = a.ocrKey.Peek()
	a.collectRecorderPrefs()
	for code, label := range languageLabels {
		if label == a.ocrLanguage.Peek() {
			p.OCRLanguage = code
		}
	}
}

func (a *AppState) resetWorkspace() {
	a.closeDialog()
	a.ocrRunning.Set(false)
	a.sortOpen.Set(false)
	a.filterOpen.Set(false)
	a.libraryMenuOpen.Set(false)
	a.metrics.Set(cacheMetrics{})
	a.CancelThumbnailGeneration()
	a.ocrSeq++
	a.activeModal.Set(ModalNone)
	if a.lightbox.IsOpen() {
		a.lightbox.Close()
	}
	a.lightbox.ClearCache()
	a.texCache.Clear()
	if a.thumbHashes != nil {
		a.thumbHashes.Clear()
	}
	clear(a.failures)
	clear(a.trashSelected)
	clear(a.checkedFolders)
	a.noteAssetID = ""
	a.noteDraft.Set("")
	a.tagDraft.Set("")
	a.visibleIDs = nil
	a.scrollKey = ""
	a.indexBusy.Set(false)
	a.searchQuery.Set("")
	a.folderSearch.Set("")
	a.activeKind.Set("")
	a.thumbFilter.Set(ThumbFilterAll)
	a.colorIndex.Set(-1)
	a.customColorHex.Set("")
	a.progress.Set(0)
	a.thumbProgress.Set("")
}

func (a *AppState) selectionIDs() (map[string]bool, string) {
	selected := make(map[string]bool, len(a.selectedSet))
	primary := ""
	for pos := range a.selectedSet {
		if pos < 0 || pos >= len(a.visibleIDs) {
			continue
		}
		id := a.visibleIDs[pos]
		selected[id] = true
		if pos == a.primaryVis.Peek() {
			primary = id
		}
	}
	return selected, primary
}

func (a *AppState) remapSelection(selected map[string]bool, primary string) {
	if cap(a.visibleIDs) < len(a.visibleIdx) {
		a.visibleIDs = make([]string, len(a.visibleIdx))
	} else {
		a.visibleIDs = a.visibleIDs[:len(a.visibleIdx)]
	}
	clear(a.selectedSet)
	first, next := -1, -1
	for pos, idx := range a.visibleIdx {
		id := a.catalog.Assets[idx].ID
		a.visibleIDs[pos] = id
		if selected[id] {
			a.selectedSet[pos] = true
			if first < 0 {
				first = pos
			}
			if id == primary {
				next = pos
			}
		}
	}
	if a.lightbox.IsOpen() {
		if next < 0 {
			a.lightbox.Close()
		} else {
			a.lightbox.visPos.Set(next)
		}
	}
	if next < 0 {
		next = first
	}
	a.primaryVis.Set(next)
	a.syncNoteDraftForPrimary()
	a.selectionRev.Update(func(v uint64) uint64 { return v + 1 })
}

func (a *AppState) bindWorkspace() {
	ui.Effect(func() {
		_ = a.sidebarWidth.Get()
		_ = a.folderHeight.Get()
		_ = a.collector.Get()
		_ = a.axis.Get()
		_ = a.deleteKey.Get()
		_ = a.ocrLanguage.Get()
		_ = a.ocrKey.Get()
		_ = a.cloudOCR.Get()

		_ = a.tileSize.Get()
		_ = a.activeTag.Get()
		_ = a.activeFolder.Get()
		_ = a.sortField.Get()
		_ = a.sortDesc.Get()
		a.ScheduleSavePrefs()
	})
	ui.Dynamic(func() {
		key := a.deleteKey.Get()
		if !key.IsZero() {
			ui.Shortcut(key.Mods, key.Key, func() {
				if !a.ctx.FocusTakesText() && a.activeModal.Peek() == ModalNone && a.navSection.Peek() != NavTrash {
					a.TrashSelected()
				}
			})
		}
	})
	ui.Effect(func() {
		_ = a.libraryRev.Get()
		if a.catalog == nil || a.navSection.Get() == NavTrash {
			return
		}
		dir := "asc"
		if a.sortDesc.Get() {
			dir = "desc"
		}
		tag, kind := a.activeTag.Get(), string(a.activeKind.Get())
		if tag == "" {
			tag = "all"
		}
		if kind == "" {
			kind = "all"
		}
		key := strings.Join([]string{a.catalog.Root, a.activeFolder.Get(), tag, string(a.viewMode.Get()), kind, string(a.thumbFilter.Get()), []string{"name", "date", "size", "type", "rating"}[a.sortField.Get()], dir}, "\x1f")
		if key != a.scrollKey {
			a.scrollKey = key
			a.restoring = true
			y := float32(a.prefs.ScrollPositions[key])
			a.gallery.scroll.ScrollTo(0, y)
			a.ctx.Post(func() {
				if a.scrollKey == key {
					a.gallery.scroll.ScrollTo(0, y)
					a.restoring = false
				}
			})
		}
	})
	ui.Effect(func() {
		y := float64(a.gallery.scroll.Y())
		if a.scrollKey == "" || a.restoring || a.navSection.Peek() == NavTrash || a.searchQuery.Peek() != "" {
			return
		}
		if y != a.prefs.ScrollPositions[a.scrollKey] {
			a.prefs.ScrollPositions[a.scrollKey] = y
			// Coalesce scroll preference persistence: zero locks/map clones/timers during 120Hz scroll!
			if !a.scrollDirty.Swap(true) {
				ctx := a.ctx
				a.scrollTimerMu.Lock()
				if a.scrollTimer != nil {
					a.scrollTimer.Stop()
				}
				a.scrollTimer = time.AfterFunc(450*time.Millisecond, func() {
					a.scrollDirty.Store(false)
					if ctx != nil {
						ctx.Post(a.ScheduleSavePrefs)
					}
				})
				a.scrollTimerMu.Unlock()
			}
		}
	})
	if a.prefErr != nil {
		a.Toast("无法读取本机设置，已暂停写入：" + a.prefErr.Error())
	}
	if a.awaitReconcile {
		a.awaitReconcile = false
		a.ctx.Post(a.RescanCurrentLibrary)
	}
}
