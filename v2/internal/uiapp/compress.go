package uiapp

import (
	"fmt"
	"math/rand"
	"os"
	"runtime"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"picman/internal/darwin"
	"picman/internal/imaging"
	"picman/internal/library"
)

// Image compression (see imaging.CompressFile): the dialog estimates the
// saving on a sample, the job compresses in parallel in the background and
// swaps the results in batch by batch, and the report offers an undo. The
// originals go to the Picman trash.

var compressModes = []imaging.CompressMode{imaging.CompressLossless, imaging.CompressHigh, imaging.CompressSmall}

var compressModeNames = []string{"无损", "高画质", "更小"}

var compressModeHints = []string{
	"像素完全不变。JPG 转为 JPEG XL 后可原样还原为原来的 JPG 文件。",
	"肉眼看不出差别（视觉无损），体积明显更小。推荐。",
	"体积更小，画质仍然很高，放大细看才可能察觉差别。",
}

type compressTarget struct {
	id, name, path string
	info           os.FileInfo
}

type compressSkip struct {
	reason string
	count  int
}

// compressState is the dialog's and the running job's state.
type compressState struct {
	mode     *ui.Signal[int]
	stripGPS *ui.Signal[bool]
	resize   *ui.Signal[bool]
	maxEdge  *ui.Signal[float64]
	estimate *ui.Signal[string]
	rev      *ui.Signal[int]

	scope      string // "已选 12 项" / "文件夹 /Photos"
	targets    []compressTarget
	ineligible int   // not JPG/PNG
	totalBytes int64 // of targets
	estSeq     int

	// report
	done        int
	oldBytes    int64
	newBytes    int64
	skips       []compressSkip
	failures    []jobFailure
	trashIDs    []string
	cancelled   int
	reportTitle string
}

func newCompressState() *compressState {
	return &compressState{
		mode:     ui.NewSignal(1),
		stripGPS: ui.NewSignal(false),
		resize:   ui.NewSignal(false),
		maxEdge:  ui.NewSignal(4096.0),
		estimate: ui.NewSignal(""),
		rev:      ui.NewSignal(0),
	}
}

func (cs *compressState) options() imaging.CompressOptions {
	o := imaging.CompressOptions{Mode: compressModes[cs.mode.Peek()], StripGPS: cs.stripGPS.Peek()}
	if cs.resize.Peek() && o.Mode != imaging.CompressLossless {
		o.MaxEdge = int(cs.maxEdge.Peek())
	}
	return o
}

// OpenCompressSelection opens the compression dialog for the selection.
func (a *AppState) OpenCompressSelection() {
	if a.catalog == nil || len(a.selectedSet) == 0 {
		return
	}
	idxs := a.SelectedCatalogIndices()
	a.openCompress(fmt.Sprintf("已选 %d 项", len(idxs)), idxs)
}

// OpenCompressFolder opens the compression dialog for a folder and its
// subfolders.
func (a *AppState) OpenCompressFolder(folder string) {
	if a.catalog == nil {
		return
	}
	var idxs []int
	prefix := strings.TrimSuffix(folder, "/") + "/"
	for i := range a.catalog.Assets {
		f := a.catalog.Assets[i].Folder
		if folder == "/" || f == folder || strings.HasPrefix(f, prefix) {
			idxs = append(idxs, i)
		}
	}
	name := folder
	if folder == "/" {
		name = "整个资源库"
	}
	a.openCompress("文件夹 "+name, idxs)
}

func (a *AppState) openCompress(scope string, idxs []int) {
	if a.batchRunning.Peek() {
		a.Toast("有任务正在进行，请稍后再试")
		return
	}
	if !darwin.CodecsAvailable() {
		a.Toast("压缩组件缺失，请重新安装 Picman")
		return
	}
	cs := a.compress
	cs.scope = scope
	cs.targets = cs.targets[:0]
	cs.ineligible, cs.totalBytes = 0, 0
	for _, i := range idxs {
		r := a.catalog.Assets[i]
		if !imaging.CanCompressKind(r.Kind) {
			cs.ineligible++
			continue
		}
		st, err := os.Lstat(r.SourcePath)
		if err != nil || !st.Mode().IsRegular() {
			cs.ineligible++
			continue
		}
		cs.targets = append(cs.targets, compressTarget{id: r.ID, name: r.Name, path: r.SourcePath, info: st})
		cs.totalBytes += st.Size()
	}
	cs.rev.Update(func(v int) int { return v + 1 })
	a.activeModal.Set(ModalCompress)
	a.estimateCompression()
}

// estimateCompression compresses a few sample files in the background and
// extrapolates the saving to all targets.
func (a *AppState) estimateCompression() {
	cs := a.compress
	cs.estSeq++
	seq := cs.estSeq
	if len(cs.targets) == 0 {
		cs.estimate.Set("")
		return
	}
	cs.estimate.Set("正在估算可节省的空间…")
	// Sample the files around the median size: tiny and huge ones are
	// not typical.
	sorted := slices.Clone(cs.targets)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].info.Size() < sorted[j].info.Size() })
	n := min(4, len(sorted))
	r := rand.New(rand.NewSource(int64(len(sorted))))
	lo, hi := len(sorted)/4, len(sorted)*3/4
	if hi-lo < n {
		lo, hi = 0, len(sorted)
	}
	var sample []compressTarget
	for _, k := range r.Perm(hi - lo)[:n] {
		sample = append(sample, sorted[lo+k])
	}
	opts := cs.options()
	ctx := a.ctx
	go func() {
		var oldSum, newSum int64
		var wg sync.WaitGroup
		var mu sync.Mutex
		for _, t := range sample {
			wg.Add(1)
			go func() {
				defer wg.Done()
				o := opts
				o.Threads = max(1, runtime.NumCPU()/len(sample))
				res, err := imaging.CompressFile(t.path, o)
				mu.Lock()
				defer mu.Unlock()
				oldSum += t.info.Size()
				if err == nil {
					newSum += int64(len(res.Data))
				} else {
					newSum += t.info.Size()
				}
			}()
		}
		wg.Wait()
		msg := "这些图片已经很精简，预计节省很少"
		if oldSum > 0 && newSum < oldSum {
			ratio := 1 - float64(newSum)/float64(oldSum)
			if ratio >= 0.02 {
				msg = fmt.Sprintf("预计节省约 %s（约 %.0f%%，按 %d 张样本估算）", FormatBytes(int64(float64(cs.totalBytes)*ratio)), ratio*100, len(sample))
			}
		}
		post := func() {
			if cs.estSeq == seq {
				cs.estimate.Set(msg)
			}
		}
		if ctx != nil {
			ctx.Post(post)
		} else {
			post()
		}
	}()
}

// StartCompression runs the job over the dialog's targets.
func (a *AppState) StartCompression() {
	cs := a.compress
	if a.batchRunning.Peek() || a.catalog == nil || len(cs.targets) == 0 {
		return
	}
	opts := cs.options()
	targets := slices.Clone(cs.targets)
	c := a.catalog
	cs.done, cs.oldBytes, cs.newBytes, cs.cancelled = 0, 0, 0, 0
	cs.skips, cs.failures, cs.trashIDs = nil, nil, nil
	a.closeDialog()
	a.CancelThumbnailGeneration()
	a.batchRunning.Set(true)
	a.jobCancel.Store(false)
	a.jobProgress.Set(fmt.Sprintf("压缩 0/%d", len(targets)))

	workers := min(len(targets), max(1, runtime.NumCPU()/4))
	opts.Threads = max(1, runtime.NumCPU()/workers)
	jobs := make(chan compressTarget)
	results := make(chan compressOutcome)
	var processed, saved atomic.Int64
	go func() {
		defer close(jobs)
		for _, t := range targets {
			if a.jobCancel.Load() {
				return
			}
			jobs <- t
		}
	}()
	var wg sync.WaitGroup
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			darwin.LowerCurrentThreadQoS()
			for t := range jobs {
				o := compressOutcome{t: t}
				if st, err := os.Lstat(t.path); err != nil || !os.SameFile(st, t.info) || !st.ModTime().Equal(t.info.ModTime()) {
					o.err = errJobChanged
				} else if o.res, o.err = imaging.CompressFile(t.path, opts); o.err == nil {
					o.tmp, o.err = imaging.WriteCompressedTemp(t.path, o.res)
				}
				results <- o
			}
		}()
	}
	go func() { wg.Wait(); close(results) }()

	// Results are swapped in batches on the UI thread, so the library stays
	// consistent and finished work is kept even if the app quits mid-job.
	var pending []compressOutcome
	var mu sync.Mutex
	flush := func(final bool) {
		mu.Lock()
		batch := pending
		pending = nil
		mu.Unlock()
		done := func() {
			a.commitCompressed(c, batch)
			if final {
				a.finishCompression(len(targets))
			}
		}
		if a.ctx != nil {
			a.ctx.Post(done)
		} else {
			done()
		}
	}
	run := func() {
		last := time.Now()
		for o := range results {
			n := processed.Add(1)
			if o.err == nil {
				saved.Add(o.t.info.Size() - int64(len(o.res.Data)))
			}
			mu.Lock()
			pending = append(pending, o)
			big := len(pending) >= 50
			mu.Unlock()
			if big || time.Since(last) > 2*time.Second {
				flush(false)
				last = time.Now()
			}
			msg := fmt.Sprintf("压缩 %d/%d · 已节省 %s", n, len(targets), FormatBytes(max(0, saved.Load())))
			if a.ctx != nil {
				a.ctx.Post(func() { a.jobProgress.Set(msg) })
			}
		}
		flush(true)
	}
	if a.ctx == nil {
		run() // headless (tests)
		return
	}
	a.saveWrites.Go(run)
}

type compressOutcome struct {
	t   compressTarget
	res *imaging.CompressResult
	tmp string
	err error
}

// commitCompressed swaps a batch of results into the library and records
// skips and failures for the report.
func (a *AppState) commitCompressed(c *library.Catalog, batch []compressOutcome) {
	cs := a.compress
	var reps []library.Replacement
	byID := map[string]compressOutcome{}
	for _, o := range batch {
		switch {
		case o.err == nil:
			reps = append(reps, library.Replacement{ID: o.t.id, Info: o.t.info, TmpPath: o.tmp, Ext: o.res.Ext, W: o.res.W, H: o.res.H})
			byID[o.t.id] = o
		case imaging.IsSkip(o.err):
			cs.addSkip(o.err.Error())
		default:
			cs.failures = append(cs.failures, jobFailure{Name: o.t.name, Reason: friendlyError(o.err)})
		}
	}
	if len(reps) == 0 {
		return
	}
	if a.catalog != c {
		for _, r := range reps {
			os.Remove(r.TmpPath)
		}
		return
	}
	done, skipped, err := c.ReplaceWithCompressed(reps)
	if err != nil {
		for _, r := range reps {
			cs.failures = append(cs.failures, jobFailure{Name: byID[r.ID].t.name, Reason: friendlyError(err)})
		}
		return
	}
	for id, e := range skipped {
		cs.failures = append(cs.failures, jobFailure{Name: byID[id].t.name, Reason: e.Error()})
	}
	for _, d := range done {
		o := byID[d.OldID]
		cs.done++
		cs.oldBytes += o.t.info.Size()
		cs.newBytes += int64(len(o.res.Data))
		cs.trashIDs = append(cs.trashIDs, d.Trash.ID)
		a.texCache.Invalidate(o.t.id)
		delete(a.failures, o.t.id)
	}
	a.lightbox.ClearCache()
	a.ClearSelection()
	a.texRev.Update(func(v uint64) uint64 { return v + 1 })
	a.libraryRev.Update(func(v uint64) uint64 { return v + 1 })
	a.RecomputeFilter()
	a.saveCatalog(c)
	a.refreshTrash()
}

func (cs *compressState) addSkip(reason string) {
	for i := range cs.skips {
		if cs.skips[i].reason == reason {
			cs.skips[i].count++
			return
		}
	}
	cs.skips = append(cs.skips, compressSkip{reason: reason, count: 1})
}

func (a *AppState) finishCompression(total int) {
	cs := a.compress
	a.batchRunning.Set(false)
	a.jobProgress.Set("")
	skipped := 0
	for _, k := range cs.skips {
		skipped += k.count
	}
	cs.cancelled = max(0, total-cs.done-skipped-len(cs.failures))
	a.autoThumbnails()
	msg := fmt.Sprintf("已压缩 %d 张，节省 %s", cs.done, FormatBytes(cs.oldBytes-cs.newBytes))
	a.statusMsg.Set(msg)
	cs.rev.Update(func(v int) int { return v + 1 })
	a.activeModal.Set(ModalCompressReport)
}

// UndoCompression restores the originals of the last compression job.
func (a *AppState) UndoCompression() {
	cs := a.compress
	ids := cs.trashIDs
	cs.trashIDs = nil
	a.closeDialog()
	if a.catalog == nil || len(ids) == 0 {
		return
	}
	n, err := a.catalog.RestoreFromTrash(ids)
	if err != nil {
		a.ToastError("撤销压缩", err)
		return
	}
	a.texRev.Update(func(v uint64) uint64 { return v + 1 })
	a.refreshTrash()
	a.RecomputeFilter()
	a.libraryRev.Update(func(v uint64) uint64 { return v + 1 })
	a.saveCatalog(a.catalog)
	a.autoThumbnails()
	a.Toast(fmt.Sprintf("已撤销压缩，还原 %d 张原图", n))
}

// FreeCompressedOriginals permanently deletes the originals the last job put
// in the trash, which is what actually frees the disk space.
func (a *AppState) FreeCompressedOriginals() {
	cs := a.compress
	ids := cs.trashIDs
	cs.trashIDs = nil
	a.closeDialog()
	if a.catalog == nil || len(ids) == 0 {
		return
	}
	if err := a.catalog.DeleteFromTrash(ids); err != nil {
		a.ToastError("删除原图", err)
	}
	a.refreshTrash()
	a.Toast(fmt.Sprintf("已永久删除 %d 张原图，释放 %s", len(ids), FormatBytes(cs.oldBytes)))
}

func (a *AppState) renderCompressModal() {
	cs := a.compress
	tok := a.tokens()
	_ = cs.rev.Get()
	a.modalCard(440, func() {
		ui.Text("压缩图片").Style(s.FontSize(fsTitle), s.FontWeight(wSemibold))
		summary := fmt.Sprintf("%s · %d 张 JPG/PNG，共 %s", cs.scope, len(cs.targets), FormatBytes(cs.totalBytes))
		if cs.ineligible > 0 {
			summary += fmt.Sprintf("（另有 %d 项为其他格式，不处理）", cs.ineligible)
		}
		hint(summary)
		ui.Column().Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
			ui.Text("画质").Style(s.FontSize(fsMeta), s.TextColor(tok.Text2))
			ui.Segmented(cs.mode, compressModeNames...).FillEqually().Label("画质")
			ui.Text(func() string { return compressModeHints[cs.mode.Get()] }).Style(s.FontSize(fsMeta), s.TextColor(tok.Muted))
		})
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8)).Children(func() {
			ui.Checkbox(cs.resize, "限制最长边").Style(s.Grow(1), s.FontSize(fsBody)).Disabled(func() bool { return cs.mode.Get() == 0 })
			ui.NumberInput(cs.maxEdge, 512, 16000, 1).Style(s.Width(110)).Disabled(func() bool { return !cs.resize.Get() || cs.mode.Get() == 0 })
			ui.Text("px").Style(s.FontSize(fsMeta), s.TextColor(tok.Muted))
		})
		ui.Checkbox(cs.stripGPS, "移除照片中的位置信息（GPS）").Style(s.FontSize(fsBody))
		ui.Text(cs.estimate).Style(s.Width(s.Fill), s.Padding(8, 10), s.FontSize(fsBody), s.Radius(rSM), s.Background(tok.Hover), s.TextColor(tok.Text2))
		hint("压缩为 JPEG XL / WebP 格式，标签、评分、备注和拍摄信息都会保留。原图移入 Picman 回收站，可随时撤销。")
		line(func() {
			ui.Spacer()
			a.action("取消", "", a.closeDialog)
			ui.PrimaryButton("开始压缩").Disabled(func() bool { return len(cs.targets) == 0 || a.batchRunning.Get() }).OnClick(a.StartCompression)
		})
	})
}

func (a *AppState) renderCompressReport() {
	cs := a.compress
	tok := a.tokens()
	a.modalCard(460, func() {
		ui.Text("压缩完成").Style(s.FontSize(fsTitle), s.FontWeight(wSemibold))
		if cs.done > 0 {
			pct := 100 * float64(cs.oldBytes-cs.newBytes) / float64(max(1, cs.oldBytes))
			ui.Text(fmt.Sprintf("已压缩 %d 张：%s → %s，节省 %s（%.0f%%）", cs.done, FormatBytes(cs.oldBytes), FormatBytes(cs.newBytes), FormatBytes(cs.oldBytes-cs.newBytes), pct)).Style(s.FontSize(fsBody))
		} else {
			ui.Text("没有图片需要压缩。").Style(s.FontSize(fsBody))
		}
		ui.ScrollView().Style(s.Width(s.Fill), s.MaxHeight(200)).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Gap(5)).Children(func() {
				for _, k := range cs.skips {
					ui.Text(fmt.Sprintf("跳过 %d 张：%s", k.count, k.reason)).Style(s.FontSize(fsMeta), s.TextColor(tok.Text2))
				}
				if cs.cancelled > 0 {
					ui.Text(fmt.Sprintf("取消 %d 张（原图未改动）", cs.cancelled)).Style(s.FontSize(fsMeta), s.TextColor(tok.Text2))
				}
				for _, f := range cs.failures {
					ui.Text(f.Name+"："+f.Reason).Style(s.FontSize(fsMeta), s.TextColor(tok.Danger))
				}
			})
		})
		if cs.done > 0 {
			hint("原图在 Picman 回收站里，空间要在删除原图后才会释放。确认效果满意后再删除。")
		}
		line(func() {
			if len(cs.trashIDs) > 0 {
				a.action("撤销压缩", "", a.UndoCompression)
				a.action("删除原图以释放空间", "trash", a.FreeCompressedOriginals)
			}
			ui.Spacer()
			ui.PrimaryButton("好").OnClick(a.closeDialog)
		})
	})
}
