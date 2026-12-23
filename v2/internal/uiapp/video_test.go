package uiapp

import (
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"picman/internal/protocol"

	"github.com/egoist/mygo/ui"
)

// TestVideoInLibrary: a video is listed, gets a poster thumbnail, and plays
// in the viewer with its control bar; Space pauses it; stepping to an image
// closes the player.
func TestVideoInLibrary(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	root := t.TempDir()
	clip, err := os.ReadFile("testdata/clip.mp4")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "a-clip.mp4"), clip, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "b-clip.mov"), clip, 0o644); err != nil {
		t.Fatal(err)
	}
	img := image.NewRGBA(image.Rect(0, 0, 200, 120))
	for i := range img.Pix {
		img.Pix[i] = 200
	}
	img.Set(10, 10, color.RGBA{255, 0, 0, 255})
	f, _ := os.Create(filepath.Join(root, "c-image.png"))
	_ = png.Encode(f, img)
	f.Close()

	a := NewAppState(root)
	defer a.Close()
	// The extension is written into HOME in the background at start.
	defer func() { _, _ = a.ensureExtension() }()
	a.themePref.Set("light")
	v := ui.NewTester(a.View, 1280, 820)
	defer v.Close()

	// Wait for the library and the thumbnails (a new library asks first).
	v.Advance(100 * time.Millisecond)
	a.closeDialog()
	a.StartThumbnailGeneration(false, false)
	videoPos := -1
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		v.Advance(50 * time.Millisecond)
		time.Sleep(20 * time.Millisecond)
		if a.catalog == nil {
			continue
		}
		ready := 0
		for pos, i := range a.visibleIdx {
			as := &a.catalog.Assets[i]
			if as.Name == "a-clip.mp4" {
				videoPos = pos
			}
			if as.ThumbnailReady {
				ready++
			}
		}
		if videoPos >= 0 && ready == 3 {
			break
		}
	}
	if videoPos < 0 {
		t.Fatal("video not listed")
	}
	as := &a.catalog.Assets[a.visibleIdx[videoPos]]
	if as.Kind != protocol.KindMP4 || !as.ThumbnailReady {
		t.Fatalf("video asset: kind %q thumbnail ready %v", as.Kind, as.ThumbnailReady)
	}
	if as.Width != 320 || as.Height != 180 {
		t.Fatalf("video size %dx%d, want 320x180", as.Width, as.Height)
	}
	capturePage(t, v, "video-grid")

	// The video filter keeps the two videos.
	a.activeKind.Set(protocol.KindVideo)
	v.Advance(60 * time.Millisecond)
	if len(a.visibleIdx) != 2 {
		t.Fatalf("video filter shows %d, want 2", len(a.visibleIdx))
	}
	a.activeKind.Set("")
	v.Advance(60 * time.Millisecond)
	for pos, i := range a.visibleIdx {
		if a.catalog.Assets[i].Name == "a-clip.mp4" {
			videoPos = pos
		}
	}

	rect, _ := a.gallery.TileWindowRect(videoPos)
	a.lightbox.Open(videoPos, rect)
	for i := 0; i < 20; i++ {
		v.Advance(50 * time.Millisecond)
	}
	if lbVid.player == nil {
		t.Fatal("no player for the video")
	}
	if _, ok := v.Find("视频进度"); !ok {
		t.Fatal("no video control bar")
	}
	time.Sleep(300 * time.Millisecond)
	v.Advance(100 * time.Millisecond)
	capturePage(t, v, "video-viewer")

	if !lbVid.playing.Peek() {
		t.Fatal("video does not play on open")
	}
	v.Key(0, ui.KeySpace)
	v.Advance(30 * time.Millisecond)
	if lbVid.playing.Peek() || !a.lightbox.IsOpen() {
		t.Fatalf("space: playing %v, viewer open %v; want paused and open", lbVid.playing.Peek(), a.lightbox.IsOpen())
	}

	// Step to the image: the player closes.
	for pos, i := range a.visibleIdx {
		if a.catalog.Assets[i].Name == "c-image.png" {
			a.lightbox.stepTo(pos)
		}
	}
	v.Advance(50 * time.Millisecond)
	if lbVid.player != nil {
		t.Fatal("player kept on an image")
	}
	a.lightbox.Close()
	v.Advance(50 * time.Millisecond)
}
