package uiapp

import (
	"fmt"
	"image/color"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// While thumbnails are being made the text index slows down but keeps
// going: on a large library, waiting for every thumbnail showed 0 for many
// minutes.
func TestTextIndexProgressesWhileThumbnailing(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	root := t.TempDir()
	for i := 0; i < 12; i++ {
		createTestPNG(t, filepath.Join(root, fmt.Sprintf("img-%03d.png", i)), 300, 200, color.RGBA{R: uint8(i * 9), G: 90, B: 160, A: 255})
	}
	a := NewAppState(root)
	defer a.Close()
	v := ui.NewTester(a.View, 1280, 820)
	defer v.Close()
	a.thumbRunning.Set(true) // as during a long thumbnail run
	a.watchEnabled = true
	a.scheduleTextIndex()
	sawSlow := false
	for i := 0; i < 60 && a.textIdxDone.Peek() < 12; i++ {
		v.Advance(100 * time.Millisecond)
		time.Sleep(100 * time.Millisecond)
		sawSlow = sawSlow || a.textIdxStatus.Peek() == "缩略图生成中，识别放慢"
	}
	if a.textIdxDone.Peek() < 12 {
		t.Fatalf("text index stuck at %d / %d while thumbnailing: %s", a.textIdxDone.Peek(), a.textIdxTotal.Peek(), a.textIndexSummary())
	}
	if !sawSlow {
		t.Fatal("the summary never said the index is slowed by thumbnails")
	}
}
