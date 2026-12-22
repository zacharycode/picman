package uiapp

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"picman/internal/darwin"
	"picman/internal/protocol"
	"picman/internal/screenrec"
)

// Screen recording. The native module (internal/screenrec) captures, encodes
// and writes; this file starts and stops it, shows its state, keeps its
// settings and recovers recordings a crash left unfinished.

const screenCaptureSettingsURL = "x-apple.systempreferences:com.apple.preference.security?Privacy_ScreenCapture"

var (
	recQualityLabels = []string{"省空间", "标准", "高画质"}
	recQualityValues = []screenrec.Quality{screenrec.QualityCompact, screenrec.QualityStandard, screenrec.QualityHigh}
	recSizeLabels    = []string{"原始分辨率", "1080p（长边 1920）", "720p（长边 1280）"}
	recSizeValues    = []string{"native", "1080", "720"}
	recSizeEdges     = []int{0, 1920, 1280}
	recFPSLabels     = []string{"15 帧/秒", "30 帧/秒", "60 帧/秒"}
	recFPSValues     = []int{15, 30, 60}
	recCodecLabels   = []string{"HEVC（体积最小）", "H.264（兼容最好）"}
	recCodecValues   = []screenrec.Codec{screenrec.HEVC, screenrec.H264}
)

type recorderState struct {
	recOnce   sync.Once
	recImpl   screenrec.Recorder
	recErr    error
	recCaps   screenrec.Caps
	recState  *ui.Signal[screenrec.State]
	recClock  *ui.Signal[string]
	recTicker chan struct{}

	recAccessReset *ui.Signal[bool] // the permission dialog's 重置授权 ran

	recQuality, recSize, recFPS, recCodec *ui.Signal[string]
	recCursor, recSystemAudio, recMic     *ui.Signal[bool]
	recReveal                             *ui.Signal[bool]
	recDir                                *ui.Signal[string]
}

func pick[T comparable](labels []string, values []T, v T, def int) string {
	for i, x := range values {
		if x == v {
			return labels[i]
		}
	}
	return labels[def]
}

func valueOf[T any](labels []string, values []T, label string, def int) T {
	for i, l := range labels {
		if l == label {
			return values[i]
		}
	}
	return values[def]
}

func defaultRecordDir() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return filepath.Join(os.TempDir(), "Picman 录屏")
	}
	return filepath.Join(home, "Movies", "Picman 录屏")
}

func (a *AppState) initRecorder() {
	p := protocol.ScreenRecordingPrefs{}
	if a.prefs.ScreenRecording != nil {
		p = *a.prefs.ScreenRecording
	}
	dir := p.Dir
	if dir == "" {
		dir = defaultRecordDir()
	}
	a.recorderState = recorderState{
		recState:       ui.NewSignal(screenrec.Idle),
		recClock:       ui.NewSignal(""),
		recAccessReset: ui.NewSignal(false),
		recQuality:     ui.NewSignal(pick(recQualityLabels, recQualityValues, screenrec.Quality(p.Quality), 1)),
		recSize:        ui.NewSignal(pick(recSizeLabels, recSizeValues, p.Resolution, 0)),
		recFPS:         ui.NewSignal(pick(recFPSLabels, recFPSValues, p.FPS, 1)),
		recCodec:       ui.NewSignal(pick(recCodecLabels, recCodecValues, screenrec.Codec(p.Codec), 0)),
		recCursor:      ui.NewSignal(!p.HideCursor),
		recSystemAudio: ui.NewSignal(p.SystemAudio),
		recMic:         ui.NewSignal(p.Microphone),
		recReveal:      ui.NewSignal(!p.NoReveal),
		recDir:         ui.NewSignal(dir),
	}
}

func (a *AppState) collectRecorderPrefs() {
	if a.recQuality == nil {
		return
	}
	dir := a.recDir.Peek()
	if dir == defaultRecordDir() {
		dir = ""
	}
	a.prefs.ScreenRecording = &protocol.ScreenRecordingPrefs{
		Quality:     string(valueOf(recQualityLabels, recQualityValues, a.recQuality.Peek(), 1)),
		Resolution:  valueOf(recSizeLabels, recSizeValues, a.recSize.Peek(), 0),
		FPS:         valueOf(recFPSLabels, recFPSValues, a.recFPS.Peek(), 1),
		Codec:       string(valueOf(recCodecLabels, recCodecValues, a.recCodec.Peek(), 0)),
		HideCursor:  !a.recCursor.Peek(),
		SystemAudio: a.recSystemAudio.Peek(),
		Microphone:  a.recMic.Peek(),
		Dir:         dir,
		NoReveal:    !a.recReveal.Peek(),
	}
}

// recorder returns the native recorder, made on first use.
func (a *AppState) recorder() (screenrec.Recorder, error) {
	a.recOnce.Do(func() {
		a.recImpl, a.recErr = screenrec.NewRecorder()
		if a.recErr == nil {
			a.recCaps, _ = a.recImpl.Caps()
		}
	})
	return a.recImpl, a.recErr
}

func (a *AppState) bindRecorder() {
	if os.Getenv("PICMAN_SCREENREC_AUTOPICK") == "1" {
		// Development only: start a recording by itself (see Overlay.swift).
		time.AfterFunc(2*time.Second, func() {
			if a.ctx != nil {
				a.ctx.Post(func() { a.ToggleRecording(0) })
			}
		})
	}
	ui.Effect(func() {
		_ = a.recQuality.Get()
		_ = a.recSize.Get()
		_ = a.recFPS.Get()
		_ = a.recCodec.Get()
		_ = a.recCursor.Get()
		_ = a.recSystemAudio.Get()
		_ = a.recMic.Get()
		_ = a.recReveal.Get()
		_ = a.recDir.Get()
		a.ScheduleSavePrefs()
	})
	ui.Shortcut(ui.Cmd|ui.Shift, ui.KeyR, func() {
		if a.ctx.FocusTakesText() {
			return
		}
		a.ToggleRecording(0)
	})
	go a.recoverRecordings()
}

func (a *AppState) recordingOptions(display int64) screenrec.Options {
	codec := valueOf(recCodecLabels, recCodecValues, a.recCodec.Peek(), 0)
	if codec == screenrec.HEVC && !a.recCaps.HEVC {
		codec = screenrec.H264
	}
	return screenrec.Options{
		Dir:          a.recDir.Peek(),
		BaseName:     "Picman 录屏 " + time.Now().Format("2006-01-02 15.04.05"),
		FPS:          valueOf(recFPSLabels, recFPSValues, a.recFPS.Peek(), 1),
		MaxLongEdge:  valueOf(recSizeLabels, recSizeEdges, a.recSize.Peek(), 0),
		BitsPerPixel: screenrec.BitsPerPixel(valueOf(recQualityLabels, recQualityValues, a.recQuality.Peek(), 1), codec),
		Codec:        codec,
		Cursor:       a.recCursor.Peek(),
		SystemAudio:  a.recSystemAudio.Peek(),
		Microphone:   a.recMic.Peek() && a.recCaps.Microphone,
		Display:      display,
	}
}

// ToggleRecording starts a recording (of display, or chosen on screen when
// 0), or stops the one running.
func (a *AppState) ToggleRecording(display int64) {
	r, err := a.recorder()
	if err != nil {
		a.Toast("录屏不可用：" + friendlyError(err))
		return
	}
	switch a.recState.Peek() {
	case screenrec.Recording, screenrec.Paused:
		a.StopRecording()
		return
	case screenrec.Selecting:
		_ = r.Cancel()
		return
	case screenrec.Idle:
	default:
		return
	}
	opts := a.recordingOptions(display)
	if err := os.MkdirAll(opts.Dir, 0o755); err != nil {
		a.ToastError("创建录屏文件夹", err)
		return
	}
	a.closeDialog()
	err = r.Begin(opts, func(e screenrec.Event) {
		if a.ctx != nil {
			a.ctx.Post(func() { a.onRecordingEvent(e) })
		}
	})
	switch {
	case errors.Is(err, screenrec.ErrNoPermission):
		// Every click says so: a status-bar line alone looks like nothing happened.
		a.activeModal.Set(ModalRecordAccess)
	case errors.Is(err, screenrec.ErrNoMicrophone):
		a.recordNotice("没有麦克风权限：请在「系统设置 › 隐私与安全性 › 麦克风」中允许 Picman，或在录屏设置中关闭麦克风")
	case errors.Is(err, screenrec.ErrBusy):
		a.recordNotice("正在录屏")
	case errors.Is(err, screenrec.ErrNoDisplay):
		a.recordNotice("这块屏幕已断开")
	case err != nil:
		a.ToastError("开始录屏", err)
	}
}

func (a *AppState) StopRecording() {
	if r, err := a.recorder(); err == nil {
		_ = r.Stop()
	}
}

func (a *AppState) SetRecordingPaused(paused bool) {
	if r, err := a.recorder(); err == nil {
		_ = r.SetPaused(paused)
	}
}

func (a *AppState) onRecordingEvent(e screenrec.Event) {
	switch e.Kind {
	case screenrec.EventState:
		a.recState.Set(e.State)
		switch e.State {
		case screenrec.Recording:
			a.startRecordingClock()
		case screenrec.Starting:
			a.recClock.Set("准备中")
		}
	case screenrec.EventSaved:
		a.recordingEnded()
		size := ""
		if info, err := os.Stat(e.Path); err == nil {
			size = "（" + FormatBytes(info.Size()) + "）"
		}
		msg := "录屏已保存：" + filepath.Base(e.Path) + size
		if e.Message != "" {
			msg = e.Message + " · " + msg
		}
		a.Toast(msg)
		if a.recReveal.Peek() {
			_ = darwin.RevealInFinder(e.Path)
		}
	case screenrec.EventFailed:
		a.recordingEnded()
		msg := "录屏失败：" + e.Message
		if e.Path != "" {
			msg += "（已保留文件 " + filepath.Base(e.Path) + "）"
			_ = darwin.RevealInFinder(e.Path)
		}
		a.Toast(msg)
	case screenrec.EventCancelled:
		a.recordingEnded()
	case screenrec.EventWarning:
		a.Toast(e.Message)
	}
}

func (a *AppState) recordingEnded() {
	a.recState.Set(screenrec.Idle)
	a.recClock.Set("")
	if a.recTicker != nil {
		close(a.recTicker)
		a.recTicker = nil
	}
}

// startRecordingClock updates the elapsed time and size shown in the top bar.
func (a *AppState) startRecordingClock() {
	if a.recTicker != nil {
		return
	}
	stop := make(chan struct{})
	a.recTicker = stop
	r := a.recImpl
	ctx := a.ctx
	go func() {
		t := time.NewTicker(500 * time.Millisecond)
		defer t.Stop()
		for {
			st, err := r.Status()
			if err == nil && ctx != nil {
				label := formatClock(st.Elapsed)
				if st.Bytes > 0 {
					label += " · " + FormatBytes(st.Bytes)
				}
				ctx.Post(func() {
					select {
					case <-stop:
					default:
						a.recClock.Set(label)
					}
				})
			}
			select {
			case <-stop:
				return
			case <-t.C:
			}
		}
	}()
}

func formatClock(sec float64) string {
	t := int(sec)
	if t >= 3600 {
		return fmt.Sprintf("%d:%02d:%02d", t/3600, t/60%60, t%60)
	}
	return fmt.Sprintf("%02d:%02d", t/60, t%60)
}

// recoverRecordings turns recordings a crash, a force quit or a power cut
// left unfinished into ordinary movies, at launch.
func (a *AppState) recoverRecordings() {
	r, err := a.recorder()
	if err != nil {
		return
	}
	files, err := screenrec.FindUnfinished(a.recDir.Peek())
	if err != nil || len(files) == 0 {
		return
	}
	var saved, broken []string
	for _, f := range files {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
		dst, p, err := screenrec.Recover(ctx, r, f)
		cancel()
		if err != nil {
			if dst != "" {
				broken = append(broken, filepath.Base(dst))
			}
			continue
		}
		saved = append(saved, fmt.Sprintf("%s（%s）", filepath.Base(dst), formatClock(p.Duration)))
	}
	if a.ctx == nil {
		return
	}
	a.ctx.Post(func() {
		var parts []string
		if len(saved) > 0 {
			parts = append(parts, "已恢复上次意外中断的录屏："+strings.Join(saved, "、"))
		}
		if len(broken) > 0 {
			parts = append(parts, "无法恢复的录屏已保留为："+strings.Join(broken, "、"))
		}
		a.Toast(strings.Join(parts, "；"))
	})
}

// recordingEstimate describes the size of a recording of a display with the
// current settings.
func (a *AppState) recordingEstimate(d screenrec.Display) (w, h int, perMinute int64) {
	codec := valueOf(recCodecLabels, recCodecValues, a.recCodec.Get(), 0)
	edge := valueOf(recSizeLabels, recSizeEdges, a.recSize.Get(), 0)
	fps := valueOf(recFPSLabels, recFPSValues, a.recFPS.Get(), 1)
	bpp := screenrec.BitsPerPixel(valueOf(recQualityLabels, recQualityValues, a.recQuality.Get(), 1), codec)
	w, h = screenrec.OutputSize(d.PixelWidth, d.PixelHeight, edge, codec)
	perMinute = screenrec.BytesPerMinute(w, h, fps, bpp, a.recSystemAudio.Get(), a.recMic.Get() && a.recCaps.Microphone)
	return w, h, perMinute
}

func (a *AppState) displays() []screenrec.Display {
	r, err := a.recorder()
	if err != nil {
		return nil
	}
	ds, _ := r.Displays()
	return ds
}

func (a *AppState) pickRecordDir() {
	go func() {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
			Parent:            a.window,
			Title:             "选择录屏保存位置",
			ButtonLabel:       "保存到这里",
			Directory:         true,
			CreateDirectories: true,
		})
		if err != nil || len(paths) == 0 || a.ctx == nil {
			return
		}
		a.ctx.Post(func() { a.recDir.Set(paths[0]) })
	}()
}

func (a *AppState) openRecordDir() {
	dir := a.recDir.Peek()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		a.ToastError("打开录屏文件夹", err)
		return
	}
	if err := mygo.Shell.OpenPath(dir); err != nil {
		a.ToastError("打开录屏文件夹", err)
	}
}

// renderRecordButton is the top bar's recorder control: a button that
// starts a recording (right-click lists the screens), and while recording a
// red pill with the time and size that stops it.
func (a *AppState) renderRecordButton() {
	ui.DynamicOn(func() bool {
		st := a.recState.Get()
		return st == screenrec.Starting || st == screenrec.Recording || st == screenrec.Paused || st == screenrec.Finishing
	}, func(active bool) {
		if !active {
			a.IconBtn("Video", "录", "录屏 (⌘⇧R)：单击屏幕录整屏，拖动框选区域；右键可直接选屏幕", func() bool {
				return a.recState.Get() == screenrec.Selecting
			}, func() { a.ToggleRecording(0) }).Style(s.Width(26), s.Height(26), s.Radius(6)).ContextMenu(a.recordMenu)
			return
		}
		tok := a.tokens()
		paused := func() bool { return a.recState.Get() == screenrec.Paused }
		ui.Row().
			Label("停止录屏").
			Tooltip("单击停止并保存；右键暂停或继续").
			Style(s.Height(24), s.Padding(0, 9), s.Gap(6), s.Radius(12), s.Align(s.Center), s.Cursor(s.CursorPointer),
				s.Background(s.RGBA(239, 68, 68, 0.14)), s.Hover(s.Background(s.RGBA(239, 68, 68, 0.24))), hoverFade).
			OnClick(a.StopRecording).
			ContextMenu(func(m *ui.Menu) {
				if paused() {
					m.Item("继续录制").OnClick(func() { a.SetRecordingPaused(false) })
				} else {
					m.Item("暂停录制").OnClick(func() { a.SetRecordingPaused(true) })
				}
				m.Item("停止并保存").OnClick(a.StopRecording)
			}).
			Children(func() {
				ui.Box().Style(s.Width(8), s.Height(8), s.Radius(4), s.NoShrink(true), s.Background(func() s.Color {
					if paused() || a.recState.Get() == screenrec.Finishing {
						return tok.Muted
					}
					return tok.Danger
				}))
				ui.Text(func() string {
					switch a.recState.Get() {
					case screenrec.Finishing:
						return "保存中…"
					case screenrec.Paused:
						return "已暂停 " + a.recClock.Get()
					}
					return a.recClock.Get()
				}).Style(s.FontSize(11.5), s.FontWeight(s.Weight(500)), s.FontFeatures("tnum"), s.TextColor(tok.Danger), s.SingleLine(true))
				RenderSymbol("Square", 11, tok.Danger, "■")
			})
	})
}

func (a *AppState) recordMenu(m *ui.Menu) {
	m.Item("框选区域或单击屏幕… (⌘⇧R)").OnClick(func() { a.ToggleRecording(0) })
	ds := a.displays()
	if len(ds) > 0 {
		m.Separator()
		for _, d := range ds {
			id := d.ID
			label := fmt.Sprintf("录制整个屏幕：%s（%d×%d）", d.Name, d.PixelWidth, d.PixelHeight)
			if d.Main && len(ds) > 1 {
				label += " · 主屏幕"
			}
			m.Item(label).OnClick(func() { a.ToggleRecording(id) })
		}
	}
	m.Separator()
	m.Item("录屏设置…").OnClick(func() { a.OpenSettings(); a.settingsTab.Set("record") })
	m.Item("打开录屏文件夹").OnClick(a.openRecordDir)
}

func (a *AppState) renderSettingsRecordTab() {
	tok := a.tokens()
	_, recErr := a.recorder()
	if recErr != nil {
		a.settingsGroup("录屏", func() {
			a.settingsRow("录屏不可用", friendlyError(recErr), false, nil)
		})
		return
	}

	a.settingsGroup("画质与体积", func() {
		a.settingsRow("画质", "码率越高越清晰；文字和界面用「标准」已很清楚", true, func() {
			ui.Select(a.recQuality, recQualityLabels).Style(s.Width(150), s.Height(28))
		})
		a.settingsRow("分辨率", "原始分辨率最清晰；视网膜屏降到 1080p 体积约为四分之一", true, func() {
			ui.Select(a.recSize, recSizeLabels).Style(s.Width(150), s.Height(28))
		})
		a.settingsRow("帧率", "演示和教程 30 帧足够；画面快速滚动或动画选 60 帧", true, func() {
			ui.Select(a.recFPS, recFPSLabels).Style(s.Width(150), s.Height(28))
		})
		a.settingsRow("编码", "两者都由芯片硬件编码，几乎不占 CPU", true, func() {
			ui.Select(a.recCodec, recCodecLabels).Style(s.Width(150), s.Height(28))
		})
		// The estimate, for every screen.
		ui.Column().Style(s.Width(s.Fill), s.Padding(10, 14, 12, 14), s.Gap(6)).Children(func() {
			ui.Text("预估大小").Style(s.FontSize(12), s.FontWeight(s.Weight(600)), s.TextColor(tok.TextStrong))
			ds := a.displays()
			if len(ds) == 0 {
				ds = []screenrec.Display{{Name: "1080p 屏幕（参考）", PixelWidth: 1920, PixelHeight: 1080}}
			}
			for _, d := range ds {
				ui.Column().Style(s.Width(s.Fill), s.Gap(1)).Children(func() {
					ui.Text(d.Name).Tooltip(d.Name).Style(s.Width(s.Fill), s.FontSize(11.5), s.TextColor(tok.Text2), s.SingleLine(true))
					ui.Text(func() string {
						w, h, perMin := a.recordingEstimate(d)
						return fmt.Sprintf("%d×%d · 每分钟最多约 %s · 1 小时最多约 %s", w, h, FormatBytes(perMin), FormatBytes(perMin*60))
					}).Style(s.Width(s.Fill), s.FontSize(12), s.FontWeight(s.Weight(500)), s.FontFeatures("tnum"), s.TextColor(tok.TextStrong))
				})
			}
			hint("这是画面一直在变化时的上限。画面静止时几乎不增加体积，框选区域按面积相应更小，所以实际文件通常远小于上限。")
		})
	})

	a.settingsGroup("内容", func() {
		a.settingsRow("显示鼠标指针", "", true, func() {
			ui.Checkbox(a.recCursor, "").Label("录制鼠标指针")
		})
		a.settingsRow("录制系统声音", "电脑播放的声音，不含 Picman 自身", true, func() {
			ui.Checkbox(a.recSystemAudio, "").Label("录制系统声音")
		})
		micHint := "录制你的讲解"
		if !a.recCaps.Microphone {
			micHint = "需要 macOS 15 或更新版本（开发模式下也不可用）"
		}
		a.settingsRow("录制麦克风", micHint, false, func() {
			ui.Checkbox(a.recMic, "").Label("录制麦克风").Disabled(!a.recCaps.Microphone)
		})
	})

	a.settingsGroup("保存与权限", func() {
		a.settingsRow("保存位置", "", true, func() {
			ui.Row().Style(s.Gap(6), s.Align(s.Center), s.MinWidth(0)).Children(func() {
				ui.Text(func() string {
					d := a.recDir.Get()
					if home, err := os.UserHomeDir(); err == nil && strings.HasPrefix(d, home) {
						d = "~" + strings.TrimPrefix(d, home)
					}
					return d
				}).Tooltip(a.recDir.Peek()).Style(s.FontSize(11.5), s.TextColor(tok.Text2), s.SingleLine(true), s.MaxWidth(170))
				a.action("更改…", "", a.pickRecordDir).Style(s.Height(28), s.Padding(0, 10))
				a.action("打开", "", a.openRecordDir).Style(s.Height(28), s.Padding(0, 10))
			})
		})
		a.settingsRow("保存后在 Finder 中显示", "", true, func() {
			ui.Checkbox(a.recReveal, "").Label("保存后在 Finder 中显示")
		})
		allowed, _ := a.recImpl.Permission(false)
		sub := "已允许"
		if !allowed {
			sub = "未允许：在系统设置中打开后重新打开 Picman。系统设置里已是打开状态时，那是旧版本的授权，点「重置授权」后再打开一次"
		}
		a.settingsRow("屏幕录制权限", sub, false, func() {
			if !allowed {
				a.action("重置授权", "", a.resetRecordAccess).Style(s.Height(28), s.Padding(0, 10))
				a.action("打开系统设置", "", func() { _ = mygo.Shell.OpenExternal(screenCaptureSettingsURL) }).Style(s.Height(28), s.Padding(0, 10))
			}
		})
	})

	hint("录制中每 2 秒落盘一次：断电、死机或强制退出时，最多丢失最后几秒，下次打开 Picman 会自动恢复。磁盘空间不足 1 GB、电量低于 5% 或电脑睡眠时会自动停止并保存。快捷键 ⌘⇧R 开始/停止，菜单栏上也有计时和停止按钮。")
}

// recordNotice shows msg as a toast as well as in the status bar: it answers
// a click on the record button, which must never look ignored.
func (a *AppState) recordNotice(msg string) {
	a.statusMsg.Set(msg)
	if a.ctx != nil {
		a.ctx.Toast(msg)
	}
}

// bundleID is CFBundleIdentifier in scripts/build-macos-app.sh.
const bundleID = "app.picman.desktop"

// resetRecordAccess forgets every screen recording grant macOS holds for
// Picman. A grant belongs to the exact build that got it unless the app is
// signed with a lasting identity, so after an update System Settings can
// show Picman as allowed while this build is not: switching it on again
// does nothing until the stale entry is gone.
func (a *AppState) resetRecordAccess() {
	if out, err := exec.Command("/usr/bin/tccutil", "reset", "ScreenCapture", bundleID).CombinedOutput(); err != nil {
		a.recordNotice("无法重置授权：" + strings.TrimSpace(string(out)) + "。请在系统设置的列表里选中 Picman，点「−」移除后再试")
		_ = mygo.Shell.OpenExternal(screenCaptureSettingsURL)
		return
	}
	if r, err := a.recorder(); err == nil {
		_, _ = r.Permission(true) // asks again, as for a new app
	}
	a.recAccessReset.Set(true)
	_ = mygo.Shell.OpenExternal(screenCaptureSettingsURL)
}

func (a *AppState) modalRecordAccess() {
	a.modalCard(460, func() {
		ui.Text("需要屏幕录制权限").Style(s.FontSize(14), s.FontWeight(s.Bold))
		hint("在「系统设置 › 隐私与安全性 › 录屏与系统录音」中打开 Picman 的开关，然后重新打开 Picman。")
		hint("如果那里的 Picman 已经是打开状态，那是旧版本留下的授权，这个版本用不了。点「重置授权」清掉它，再把开关打开一次。")
		ui.Show(a.recAccessReset.Get, func() {
			hint("已重置。请在系统设置里打开 Picman 的开关，然后点「重新打开 Picman」。")
		})
		line(func() {
			a.action("取消", "", a.closeDialog)
			ui.Spacer()
			a.action("重置授权", "", a.resetRecordAccess)
			a.action("打开系统设置", "", func() { _ = mygo.Shell.OpenExternal(screenCaptureSettingsURL) })
			ui.PrimaryButton("重新打开 Picman").OnClick(func() { mygo.App.Relaunch() })
		})
	})
}

// revealLog shows the app's log file (see cmd/picman/logfile.go) in Finder.
func (a *AppState) revealLog() {
	home, err := os.UserHomeDir()
	if err != nil {
		a.ToastError("打开运行日志", err)
		return
	}
	path := filepath.Join(home, "Library", "Logs", "Picman", "Picman.log")
	if _, err := os.Stat(path); err != nil {
		path = filepath.Dir(path)
		_ = os.MkdirAll(path, 0o755)
	}
	if err := darwin.RevealInFinder(path); err != nil {
		a.ToastError("打开运行日志", err)
	}
}
