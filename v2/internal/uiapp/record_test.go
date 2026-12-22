package uiapp

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"picman/internal/protocol"
	"picman/internal/screenrec"
)

func TestRecordingSettings(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	a := NewAppState("")
	defer a.Close()
	a.themePref.Set("light")
	if err := a.openSample(); err != nil {
		t.Fatal(err)
	}
	v := ui.NewTester(a.View, 1280, 820)
	defer v.Close()
	v.Advance(50 * time.Millisecond)

	if _, ok := v.Find("录屏 (⌘⇧R)：单击屏幕录整屏，拖动框选区域；右键可直接选屏幕。录制时用浮动控制条暂停、停止或放弃"); !ok {
		t.Fatal("no record button in the top bar")
	}
	a.OpenSettings()
	a.settingsTab.Set("record")
	v.Advance(50 * time.Millisecond)
	capturePage(t, v, "go-settings-record")
	for _, want := range []string{"预估大小", "保存位置", "屏幕录制权限"} {
		if !v.HasText(want) {
			t.Fatalf("record settings lack %q: %v", want, v.Texts())
		}
	}

	// A click without permission opens a dialog every time, never just a
	// status-bar line.
	a.activeModal.Set(ModalRecordAccess)
	v.Advance(50 * time.Millisecond)
	for _, want := range []string{"需要屏幕录制权限", "重置授权", "重新打开 Picman"} {
		if !v.HasText(want) {
			t.Fatalf("permission dialog lacks %q", want)
		}
	}
	capturePage(t, v, "go-record-access")
	a.closeDialog()

	// Defaults, then a change that must reach the settings file.
	if a.recQuality.Peek() != "标准" || a.recSize.Peek() != "原始分辨率" || a.recFPS.Peek() != "30 帧/秒" || a.recCodec.Peek() != "HEVC（体积最小）" {
		t.Fatalf("defaults %q %q %q %q", a.recQuality.Peek(), a.recSize.Peek(), a.recFPS.Peek(), a.recCodec.Peek())
	}
	a.recQuality.Set("省空间")
	a.recSize.Set("1080p（长边 1920）")
	a.recSystemAudio.Set(true)
	a.FlushPrefs()
	p, _, err := protocol.ReadAppSettings()
	if err != nil {
		t.Fatal(err)
	}
	r := p.ScreenRecording
	if r == nil || r.Quality != "compact" || r.Resolution != "1080" || !r.SystemAudio || r.Dir != "" {
		t.Fatalf("saved %+v", r)
	}
	opts := a.recordingOptions(0)
	if opts.MaxLongEdge != 1920 || opts.FPS != 30 || !opts.SystemAudio || opts.BitsPerPixel != screenrec.BitsPerPixel(screenrec.QualityCompact, opts.Codec) {
		t.Fatalf("options %+v", opts)
	}
}
