package uiapp

import (
	"context"
	"errors"
	"fmt"
	"os"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"picman/internal/darwin"
	"picman/internal/library"
)

// Background text index: every raster image in the library is read once with Apple
// Vision on this Mac, and the text found is stored in .picman/cache/text-index.jsonl,
// so the search box finds images by the words they show. Nothing is uploaded.
//
// One low-priority worker reads one image at a time, newest first. It waits while the
// Mac is on battery, in Low Power Mode or running hot, and while thumbnails are being
// generated, so it never competes with what the user is doing. Results become
// searchable as they arrive and are saved every 30 seconds.

type textIndexState struct {
	textIndex        *library.TextIndex // nil until loaded for the current library
	textIdxEnabled   *ui.Signal[bool]   // user preference
	textIdxPaused    *ui.Signal[bool]   // paused by the user for this session
	textIdxRunning   *ui.Signal[bool]
	textIdxStatus    *ui.Signal[string] // why the worker is waiting, or ""
	textIdxDone      *ui.Signal[int]
	textIdxWithText  *ui.Signal[int]
	textIdxTotal     *ui.Signal[int]
	textIdxCancel    context.CancelFunc
	textIdxSeq       uint64 // bumped when the index is reloaded for another library
	textIdxWorkerGen uint64 // bumped for every worker started
	textIdxReplan    bool
	thumbsBusy       atomic.Bool // mirrors thumbRunning for the worker goroutine
	textIdxForce     atomic.Bool // 立即识别: run now, on battery or hot (this session)
	textIdxSaveEvery time.Duration
}

func (a *AppState) initTextIndex() {
	p := a.prefs
	a.textIndexState = textIndexState{
		textIdxEnabled:   ui.NewSignal(p.TextIndexEnabled == nil || *p.TextIndexEnabled),
		textIdxPaused:    ui.NewSignal(false),
		textIdxRunning:   ui.NewSignal(false),
		textIdxStatus:    ui.NewSignal(""),
		textIdxDone:      ui.NewSignal(0),
		textIdxWithText:  ui.NewSignal(0),
		textIdxTotal:     ui.NewSignal(0),
		textIdxSaveEvery: 30 * time.Second,
	}
}

func (a *AppState) bindTextIndex() {
	ui.Effect(func() {
		a.thumbsBusy.Store(a.thumbRunning.Get())
	})
	ui.Watch(a.textIdxEnabled.Get, func(on, _ bool) {
		a.ScheduleSavePrefs()
		if on {
			a.scheduleTextIndex()
		} else {
			a.stopTextIndex()
		}
	})
	// A library opened at launch was opened before the UI context existed, when
	// scheduleTextIndex could not start; start it now that it can.
	a.ctx.Post(a.scheduleTextIndex)
}

// scheduleTextIndex brings the text index up to date with the current catalog: it
// loads the library's index on first use and starts the worker for images not yet read.
// It is called after a library opens and after every scan.
func (a *AppState) scheduleTextIndex() {
	if !a.watchEnabled || a.ctx == nil || a.catalog == nil || a.isSample() {
		return
	}
	root := a.catalog.Root
	if a.textIndex == nil || a.textIndex.Root() != root {
		a.stopTextIndex()
		a.textIndex = nil
		a.textIdxSeq++
		seq := a.textIdxSeq
		assets, device := slices.Clone(a.catalog.Assets), a.deviceID()
		go func() {
			x := library.LoadTextIndex(root)
			if device != "" {
				library.ImportSharedText(x, device, assets) // read once per library, not once per Mac
			}
			a.ctx.Post(func() {
				if seq != a.textIdxSeq || a.catalog == nil || a.catalog.Root != root {
					return
				}
				a.textIndex = x
				if strings.TrimSpace(a.searchQuery.Peek()) != "" {
					a.RecomputeFilter()
				}
				a.runTextIndex()
			})
		}()
		return
	}
	a.runTextIndex()
}

// runTextIndex plans the work against the catalog and starts the worker. While the
// worker runs, a new plan is deferred until it finishes.
func (a *AppState) runTextIndex() {
	x := a.textIndex
	if x == nil || a.catalog == nil {
		return
	}
	if a.textIdxRunning.Peek() {
		a.textIdxReplan = true
		return
	}
	todo, total := x.Plan(a.catalog.Assets)
	done, withText, _ := x.Counts(a.catalog.Assets)
	a.textIdxTotal.Set(total)
	a.textIdxDone.Set(done)
	a.textIdxWithText.Set(withText)
	if len(todo) == 0 || !a.textIdxEnabled.Peek() || a.textIdxPaused.Peek() {
		a.scheduleSharedIndex()
		go x.Save() // persist pruned or carried-over entries
		return
	}

	ctx, cancel := context.WithCancel(context.Background())
	a.textIdxCancel = cancel
	a.textIdxRunning.Set(true)
	a.textIdxStatus.Set("")
	a.textIdxWorkerGen++
	go a.textIndexWorker(ctx, x, todo, a.textIdxWorkerGen)
}

func (a *AppState) stopTextIndex() {
	if a.textIdxCancel != nil {
		a.textIdxCancel()
		a.textIdxCancel = nil
	}
}

// PauseTextIndex stops reading images until ResumeTextIndex (or the next launch).
func (a *AppState) PauseTextIndex() {
	a.textIdxPaused.Set(true)
	a.stopTextIndex()
}

func (a *AppState) ResumeTextIndex() {
	a.textIdxPaused.Set(false)
	a.scheduleTextIndex()
}

// ForceTextIndex runs the index now, on battery or hot, for this session.
func (a *AppState) ForceTextIndex() {
	a.textIdxForce.Store(true)
	a.textIdxStatus.Set("")
	if !a.textIdxRunning.Peek() {
		a.scheduleTextIndex()
	}
}

// ReindexAllText forgets every result and reads the whole library again.
func (a *AppState) ReindexAllText() {
	x := a.textIndex
	if x == nil {
		return
	}
	a.stopTextIndex()
	go func() {
		x.Clear()
		_ = x.Save()
		a.ctx.Post(func() {
			if a.textIndex != x {
				return
			}
			if strings.TrimSpace(a.searchQuery.Peek()) != "" {
				a.RecomputeFilter()
			}
			a.textIdxPaused.Set(false)
			a.runTextIndex()
		})
	}()
}

// textIndexWorker reads the planned images one by one until done or cancelled.
func (a *AppState) textIndexWorker(ctx context.Context, x *library.TextIndex, todo []library.TextTarget, gen uint64) {
	// Lowered QoS sticks to the OS thread, so the goroutine keeps it locked and exits
	// without unlocking: the runtime then discards the thread instead of reusing it.
	runtime.LockOSThread()
	darwin.LowerCurrentThreadQoS()

	var processed, found int
	lastPost, lastSave, lastCheck := time.Now(), time.Now(), time.Time{}
	waiting := ""
	post := func(final bool) {
		n, f, w := processed, found, waiting
		processed, found = 0, 0
		a.ctx.Post(func() {
			if gen != a.textIdxWorkerGen {
				return
			}
			if a.textIndex == x {
				a.textIdxDone.Update(func(v int) int { return min(v+n, a.textIdxTotal.Peek()) })
				a.textIdxWithText.Update(func(v int) int { return v + f })
				a.textIdxStatus.Set(w)
				if f > 0 && strings.TrimSpace(a.searchQuery.Peek()) != "" {
					a.RecomputeFilter()
				}
				if n > 0 {
					a.scheduleSharedIndex()
				}
			}
			if final {
				a.textIdxRunning.Set(false)
				a.textIdxStatus.Set("")
				a.textIdxCancel = nil
				a.scheduleSharedIndex()
				if a.textIdxReplan {
					a.textIdxReplan = false
					a.runTextIndex()
				}
			}
		})
	}
	defer func() {
		_ = x.Save()
		post(true)
	}()

	// wait blocks while background work should not run (on battery, in Low
	// Power Mode, when hot), unless the user asked to go on now; false means
	// cancelled. While thumbnails are being made it does not stop, which on a
	// large library showed 0 for many minutes: it slows down instead, so the
	// thumbnails keep the machine first and the count still moves.
	wait := func() bool {
		for {
			reason := ""
			if !a.textIdxForce.Load() && (time.Since(lastCheck) > 10*time.Second || waiting != "") {
				reason = darwin.BackgroundWorkPaused()
				lastCheck = time.Now()
			}
			slow := reason == "" && a.thumbsBusy.Load()
			status := reason
			if slow {
				status = "缩略图生成中，识别放慢"
			}
			if status != waiting {
				waiting = status
				post(false)
				lastPost = time.Now()
			}
			if reason == "" {
				if slow {
					select {
					case <-ctx.Done():
						return false
					case <-time.After(250 * time.Millisecond):
					}
				}
				return true
			}
			select {
			case <-ctx.Done():
				return false
			case <-time.After(2 * time.Second):
			}
		}
	}

	for _, t := range todo {
		if ctx.Err() != nil || !wait() {
			return
		}
		st, err := os.Stat(t.Path)
		if err != nil || st.Size() != t.Bytes || st.ModTime().UnixNano() != t.ModifiedNS {
			continue // gone or changed since planned; the next scan plans it again
		}
		text, err := darwin.RecognizeTextForIndex(t.Path)
		if errors.Is(err, errors.ErrUnsupported) {
			return // no recognizer on this platform
		}
		x.Put(t.Rel, t.Bytes, t.ModifiedNS, text, err != nil)
		processed++
		if text != "" {
			found++
		}
		if time.Since(lastPost) > time.Second {
			post(false)
			lastPost = time.Now()
		}
		if time.Since(lastSave) > a.textIdxSaveEvery {
			_ = x.Save()
			lastSave = time.Now()
		}
	}
}

// rememberRecognizedText stores text read by the single-image OCR dialog, so the image
// becomes searchable without waiting for the background worker.
func (a *AppState) rememberRecognizedText(r library.AssetRecord, text string) {
	x := a.textIndex
	if x == nil || a.catalog == nil || x.Root() != a.catalog.Root || !library.Indexable(r.Kind) {
		return
	}
	_, had := x.Text(&r)
	x.Put(r.RelativePath, r.Bytes, r.ModifiedNS, text, false)
	if !had {
		a.textIdxDone.Update(func(v int) int { return min(v+1, a.textIdxTotal.Peek()) })
		if text != "" {
			a.textIdxWithText.Update(func(v int) int { return v + 1 })
		}
	}
	a.scheduleSharedIndex()
	go x.Save()
}

func (a *AppState) closeTextIndex() {
	a.stopTextIndex()
	if x := a.textIndex; x != nil {
		_ = x.Save()
	}
	a.flushSharedIndex()
}

// textIndexSummary describes the index for the settings page.
func (a *AppState) textIndexSummary() string {
	total := a.textIdxTotal.Get()
	if a.textIndex == nil || total == 0 {
		if a.catalog == nil {
			return "打开资源库后开始建立索引"
		}
		return "当前资源库没有可识别的图片"
	}
	done := min(a.textIdxDone.Get(), total)
	msg := fmt.Sprintf("已识别 %d / %d 张，其中 %d 张含文字", done, total, a.textIdxWithText.Get())
	switch {
	case !a.textIdxEnabled.Get():
		return msg + " · 已关闭"
	case a.textIdxPaused.Get():
		return msg + " · 已暂停"
	case a.textIdxStatus.Get() != "":
		return msg + " · " + a.textIdxStatus.Get()
	case a.textIdxRunning.Get():
		return msg + " · 正在后台识别…"
	case done >= total:
		return msg + " · 已完成"
	}
	return msg
}

func (a *AppState) renderTextIndexSettings() {
	tok := a.tokens()
	a.settingsRow("搜索图片中的文字", "用 Apple Vision 在本机后台识别图片里的中英文，识别后可直接在搜索框中按文字找图；不上传图片，用电池时自动暂停", true, func() {
		ui.Checkbox(a.textIdxEnabled, "").Label("后台建立图片文字索引")
	})
	ui.Column().Style(s.Width(s.Fill), s.Padding(10, 14, 12, 14), s.Gap(8)).Children(func() {
		ui.Text(a.textIndexSummary).Style(s.FontSize(fsMeta), s.TextColor(tok.Text2), s.Width(s.Fill))
		ui.Show(func() bool { return a.textIdxEnabled.Get() && a.textIndex != nil && a.textIdxTotal.Get() > 0 }, func() {
			ui.Row().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
				ui.Show(func() bool { return !a.textIdxPaused.Get() }, func() {
					a.action("暂停识别", "Pause", a.PauseTextIndex).Style(s.Width(0), s.Grow(1), s.Height(28)).
						Disabled(func() bool { return !a.textIdxRunning.Get() })
				})
				ui.Show(a.textIdxPaused, func() {
					a.action("继续识别", "Play", a.ResumeTextIndex).Style(s.Width(0), s.Grow(1), s.Height(28))
				})
				ui.Show(func() bool {
					st := a.textIdxStatus.Get()
					return st != "" && !strings.HasPrefix(st, "缩略图生成中") && !a.textIdxPaused.Get()
				}, func() {
					a.action("立即识别", "Play", a.ForceTextIndex).Tooltip("不等接通电源或降温，现在就开始识别（本次运行有效）").Style(s.Width(0), s.Grow(1), s.Height(28))
				})
				a.action("全部重新识别", "RefreshCw", a.ReindexAllText).Style(s.Width(0), s.Grow(1), s.Height(28))
			})
		})
	})
}
