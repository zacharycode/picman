package uiapp

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"syscall"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"picman/internal/imaging"
	"picman/internal/protocol"
)

// Background image jobs (rotate, batch resize/compress): they run off the UI thread,
// show progress with a cancel button in the status bar, and end with a report that
// says which files failed and why.

type jobFailure struct {
	Name   string
	Reason string
}

type jobTarget struct {
	id, name, path string
	info           os.FileInfo
	w, h           int
	err            error
}

// friendlyError turns low-level errors into a reason a user can act on.
func friendlyError(err error) string {
	switch {
	case err == nil:
		return ""
	case errors.Is(err, fs.ErrPermission):
		return "没有权限，请在访达的“显示简介”中检查文件或文件夹的读写权限"
	case errors.Is(err, syscall.EROFS):
		return "所在磁盘是只读的，请换到可写的位置"
	case errors.Is(err, syscall.ENOSPC):
		return "磁盘空间不足，请清理后重试"
	case errors.Is(err, fs.ErrExist):
		return "目标位置已有同名文件，请先重命名"
	case errors.Is(err, fs.ErrNotExist):
		return "文件已不存在，可能已被移动或删除；可在图库空白处右键选择“刷新资源库”"
	case errors.Is(err, errJobChanged):
		return "处理前文件被其他程序修改或替换，已跳过"
	case errors.Is(err, errJobCancelled):
		return "已取消"
	case errors.Is(err, errJobUnsupported):
		return "该格式不支持写回，仅支持 JPG、PNG、WebP、HEIC"
	}
	// Drop "op /long/path:" prefixes; the action already says what was attempted.
	var pe *fs.PathError
	if errors.As(err, &pe) {
		return pe.Err.Error()
	}
	var le *os.LinkError
	if errors.As(err, &le) {
		return le.Err.Error()
	}
	return err.Error()
}

// ToastError reports a failed action with a reason the user can act on, e.g.
// "添加标签失败：没有权限，请在访达的“显示简介”中检查…".
func (a *AppState) ToastError(action string, err error) {
	msg := action + "失败：" + friendlyError(err)
	a.statusMsg.Set(msg)
	if a.ctx != nil {
		a.ctx.Toast(msg)
	}
}

var (
	errJobChanged     = errors.New("file changed")
	errJobCancelled   = errors.New("cancelled")
	errJobUnsupported = errors.New("unsupported kind")
)

// imageJob describes a background job over the selection.
type imageJob struct {
	title, verb string
	// inPlace jobs rewrite the originals (rotate, batch); others write copies (export).
	inPlace bool
	accept  func(protocol.AssetKind) bool
	// work returns the new pixel size of the file it rewrote (ignored for copies).
	work func(path string) (int, int, error)
}

// runImageJob applies work to every selected asset in the background.
func (a *AppState) runImageJob(title, verb string, work func(path string) (int, int, error)) {
	a.startImageJob(imageJob{title: title, verb: verb, inPlace: true, accept: imaging.CanModifyKind, work: work})
}

func (a *AppState) startImageJob(job imageJob) {
	title, verb, work := job.title, job.verb, job.work
	if a.batchRunning.Peek() || a.catalog == nil {
		return
	}
	var targets []jobTarget
	var failures []jobFailure
	for _, i := range a.SelectedCatalogIndices() {
		r := a.catalog.Assets[i]
		if !job.accept(r.Kind) {
			failures = append(failures, jobFailure{Name: r.Name, Reason: friendlyError(errJobUnsupported)})
			continue
		}
		st, _ := os.Lstat(r.SourcePath)
		targets = append(targets, jobTarget{id: r.ID, name: r.Name, path: r.SourcePath, info: st})
	}
	if len(targets) == 0 {
		if len(failures) > 0 {
			a.showJobReport(title, 0, failures)
		}
		return
	}
	if a.ctx == nil {
		// Headless (tests): run inline.
		for i := range targets {
			targets[i].w, targets[i].h, targets[i].err = work(targets[i].path)
		}
		a.finishImageJob(title, verb, job.inPlace, targets, failures)
		return
	}
	a.CancelThumbnailGeneration()
	a.batchRunning.Set(true)
	a.jobCancel.Store(false)
	a.jobProgress.Set(fmt.Sprintf("%s 0/%d", title, len(targets)))
	ctx, c := a.ctx, a.catalog
	a.saveWrites.Go(func() {
		for i := range targets {
			t := &targets[i]
			if a.jobCancel.Load() {
				t.err = errJobCancelled
				continue
			}
			st, e := os.Lstat(t.path)
			switch {
			case e != nil:
				t.err = e
			case t.info == nil || !st.Mode().IsRegular() || !os.SameFile(st, t.info) || !st.ModTime().Equal(t.info.ModTime()):
				t.err = errJobChanged
			default:
				t.w, t.h, t.err = work(t.path)
			}
			n := i + 1
			ctx.Post(func() { a.jobProgress.Set(fmt.Sprintf("%s %d/%d", title, n, len(targets))) })
		}
		ctx.Post(func() {
			a.batchRunning.Set(false)
			a.jobProgress.Set("")
			if a.catalog != c {
				return
			}
			a.finishImageJob(title, verb, job.inPlace, targets, failures)
		})
	})
}

func (a *AppState) finishImageJob(title, verb string, inPlace bool, targets []jobTarget, failures []jobFailure) {
	c := a.catalog
	done, cancelled := 0, 0
	for _, t := range targets {
		if t.err != nil {
			if errors.Is(t.err, errJobCancelled) {
				cancelled++
				continue
			}
			failures = append(failures, jobFailure{Name: t.name, Reason: friendlyError(t.err)})
			continue
		}
		if inPlace {
			if i := c.FindIndexByID(t.id); i >= 0 && c.Assets[i].SourcePath == t.path {
				a.updatedImage(&c.Assets[i], t.w, t.h)
			}
		}
		done++
	}
	if m := a.activeModal.Peek(); m == ModalBatch || m == ModalExport {
		a.closeDialog()
	}
	if done > 0 && inPlace {
		a.texRev.Update(func(v uint64) uint64 { return v + 1 })
		a.libraryRev.Update(func(v uint64) uint64 { return v + 1 })
		a.RecomputeFilter()
		a.saveCatalog(c)
		a.autoThumbnails()
	}
	msg := fmt.Sprintf("已%s %d 张", verb, done)
	if cancelled > 0 {
		msg += fmt.Sprintf("，取消 %d 张", cancelled)
	}
	if len(failures) > 0 {
		msg += fmt.Sprintf("，失败 %d 张", len(failures))
		a.showJobReport(title, done, failures)
	}
	a.statusMsg.Set(msg)
}

func (a *AppState) showJobReport(title string, done int, failures []jobFailure) {
	a.jobReportTitle = title
	a.jobReportDone = done
	a.jobFailures = failures
	a.activeModal.Set(ModalJobReport)
}

// CancelImageJob stops a running rotate/batch job after the current file.
func (a *AppState) CancelImageJob() {
	a.jobCancel.Store(true)
}

// RotateSelected rotates the selection in the background. JPEG and HEIC only
// change their orientation tag (lossless, metadata kept).
func (a *AppState) RotateSelected(quarterTurns int) {
	a.runImageJob("旋转", "旋转", func(path string) (int, int, error) {
		return imaging.RotateFile(path, quarterTurns)
	})
}

func (a *AppState) runBatch(opts imaging.BatchOptions) {
	a.runImageJob("批量处理", "处理", func(path string) (int, int, error) {
		return imaging.ProcessFile(path, opts)
	})
}

func (a *AppState) renderJobProgress() {
	ui.Show(func() bool { return a.jobProgress.Get() != "" }, func() {
		ui.Row().Style(s.Align(s.Center), s.Gap(6)).Children(func() {
			ui.Text(a.jobProgress).Style(s.FontSize(fsMeta), s.TextColor(func() s.Color { return a.tokens().Accent }))
			ui.Box().Label("取消").Tooltip("处理完当前文件后停止").
				Style(s.Padding(1, 6), s.Radius(rXS), s.Cursor(s.CursorPointer), s.Hover(s.Background(a.tokens().Hover)), hoverFade).
				OnClick(a.CancelImageJob).
				Children(func() {
					ui.Text("取消").Style(s.FontSize(fsMeta), s.TextColor(func() s.Color { return a.tokens().Muted }))
				})
		})
	})
}

func (a *AppState) renderJobReport() {
	a.modalCard(440, func() {
		ui.Text(fmt.Sprintf("%s：%d 张未完成", a.jobReportTitle, len(a.jobFailures))).Style(s.FontSize(fsTitle), s.FontWeight(wSemibold))
		if a.jobReportDone > 0 {
			hint(fmt.Sprintf("其余 %d 张已处理完成。以下文件未改动：", a.jobReportDone))
		} else {
			hint("以下文件未改动：")
		}
		ui.ScrollView().Style(s.Width(s.Fill), s.MaxHeight(240)).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
				for _, f := range a.jobFailures {
					ui.Column().Style(s.Width(s.Fill), s.Gap(1)).Children(func() {
						ui.Text(f.Name).Style(s.FontSize(fsBody), s.FontWeight(wMedium), s.SingleLine(true))
						ui.Text(f.Reason).Style(s.FontSize(fsMeta), s.TextColor(func() s.Color { return a.tokens().Muted }))
					})
				}
			})
		})
		line(func() {
			ui.Spacer()
			ui.PrimaryButton("好").OnClick(a.closeDialog)
		})
	})
}

// trashWithUndo moves idxs to the library trash and offers an undo action.
func (a *AppState) trashWithUndo(idxs []int) {
	created, err := a.catalog.MoveToTrash(idxs)
	if err != nil {
		a.ToastError("移入回收站", err)
		return
	}
	a.ClearSelection()
	a.refreshTrash()
	a.RecomputeFilter()
	a.libraryRev.Update(func(v uint64) uint64 { return v + 1 })
	a.saveCatalog(a.catalog)
	msg := fmt.Sprintf("已移入回收站 %d 个素材", len(created))
	a.statusMsg.Set(msg)
	if a.ctx != nil && len(created) > 0 {
		ids := trashIDs(created)
		root := a.catalog.Root
		a.ctx.ToastAction(msg, "撤销", func() {
			if a.catalog == nil || a.catalog.Root != root {
				return
			}
			a.restoreItems(ids)
		})
	}
}

func trashIDs(items []protocol.TrashItem) []string {
	ids := make([]string, len(items))
	for i, it := range items {
		ids[i] = it.ID
	}
	return ids
}
