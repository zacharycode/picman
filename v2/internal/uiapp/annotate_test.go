package uiapp

import (
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"picman/internal/darwin"

	"github.com/egoist/mygo/ui"
)

// TestAnnotateSavesANewImage draws each kind of mark on an image in the
// viewer, saves, and finds a new image beside the original, which is not
// changed: the marks are on the new one, the pixelated part is blocks.
func TestAnnotateSavesANewImage(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	root := t.TempDir()
	const W, H = 1200, 800
	img := image.NewRGBA(image.Rect(0, 0, W, H))
	for y := 0; y < H; y++ {
		for x := 0; x < W; x++ {
			// Stripes, so pixelating and blurring show.
			v := uint8(40)
			if (x/3)%2 == 0 {
				v = 230
			}
			img.Set(x, y, color.RGBA{v, v, v, 255})
		}
	}
	orig := filepath.Join(root, "shot.png")
	f, _ := os.Create(orig)
	_ = png.Encode(f, img)
	f.Close()
	before, _ := os.ReadFile(orig)

	a := NewAppState(root)
	defer a.Close()
	// The extension is written into HOME in the background at start.
	defer func() { _, _ = a.ensureExtension() }()
	a.themePref.Set("light")
	v := ui.NewTester(a.View, 1280, 820)
	defer v.Close()
	v.Advance(100 * time.Millisecond)
	a.closeDialog()
	for i := 0; i < 40 && (a.catalog == nil || len(a.visibleIdx) == 0); i++ {
		v.Advance(50 * time.Millisecond)
		time.Sleep(10 * time.Millisecond)
	}
	if a.catalog == nil || len(a.visibleIdx) != 1 {
		t.Fatal("library not open")
	}
	a.lightbox.Open(0, ui.Rect{X: 300, Y: 100, W: 100, H: 80})
	for i := 0; i < 20; i++ {
		v.Advance(50 * time.Millisecond)
	}
	if _, ok := v.Find("标注 (E)"); !ok {
		t.Fatal("no annotate button in the viewer")
	}
	v.Key(0, ui.KeyE)
	v.Advance(50 * time.Millisecond)
	an := a.annot()
	if !an.active.Peek() {
		t.Fatal("E did not open the editor")
	}
	cr, ok := v.Find("标注画布")
	if !ok {
		t.Fatal("no canvas")
	}
	v.Advance(20 * time.Millisecond)
	ir := an.imgRect
	at := func(nx, ny float32) ui.Point {
		return ui.Point{X: cr.X + ir.X + nx*ir.W, Y: cr.Y + ir.Y + ny*ir.H}
	}
	drag := func(tool annTool, x0, y0, x1, y1 float32) {
		an.tool.Set(tool)
		v.Drag(at(x0, y0), at(x1, y1))
		v.Advance(20 * time.Millisecond)
	}
	drag(annRect, 0.05, 0.05, 0.3, 0.3)
	drag(annEllipse, 0.35, 0.05, 0.6, 0.3)
	drag(annArrow, 0.65, 0.3, 0.95, 0.05)
	drag(annPen, 0.05, 0.9, 0.3, 0.6)
	drag(annMosaic, 0.4, 0.4, 0.6, 0.6)
	drag(annBlur, 0.7, 0.4, 0.95, 0.6)
	an.tool.Set(annText)
	v.ClickAt(at(0.4, 0.85))
	v.Advance(30 * time.Millisecond)
	if !an.editing.Peek() {
		t.Fatal("text tool did not start typing")
	}
	v.Type("标注 Hello")
	v.Key(0, ui.KeyEnter)
	v.Advance(30 * time.Millisecond)
	if len(an.ops) != 7 {
		t.Fatalf("ops: %d, want 7", len(an.ops))
	}
	capturePage(t, v, "annotate-editor")

	// Undo takes the last off; draw it again.
	v.Key(ui.Cmd, ui.KeyZ)
	v.Advance(20 * time.Millisecond)
	if len(an.ops) != 6 {
		t.Fatalf("after undo: %d ops, want 6", len(an.ops))
	}
	an.tool.Set(annText)
	v.ClickAt(at(0.4, 0.85))
	v.Advance(30 * time.Millisecond)
	v.Type("标注 Hello")
	v.Key(0, ui.KeyEnter)
	v.Advance(30 * time.Millisecond)

	// The viewer's keys do not reach the viewer while the editor is open.
	v.Key(0, ui.KeyRight)
	v.Key(0, ui.KeyBackspace)
	if !a.lightbox.IsOpen() || !an.active.Peek() {
		t.Fatal("a key left the editor")
	}

	v.Key(ui.Cmd, ui.KeyS)
	deadline := time.Now().Add(20 * time.Second)
	for an.active.Peek() && time.Now().Before(deadline) {
		v.Advance(40 * time.Millisecond)
		time.Sleep(20 * time.Millisecond)
	}
	if an.active.Peek() {
		t.Fatal("save did not finish")
	}
	after, _ := os.ReadFile(orig)
	if string(after) != string(before) {
		t.Fatal("the original was changed")
	}
	out := filepath.Join(root, "shot 标注.png")
	if _, err := os.Stat(out); err != nil {
		t.Fatalf("no saved image: %v", err)
	}
	found := false
	for _, i := range a.visibleIdx {
		if a.catalog.Assets[i].Name == "shot 标注.png" {
			found = true
		}
	}
	if !found {
		t.Fatal("saved image not in the library")
	}
	res, err := darwin.DecodeThumbnail(out, W)
	if err != nil {
		t.Fatal(err)
	}
	if res.Bounds().Dx() != W || res.Bounds().Dy() != H {
		t.Fatalf("saved size %v, want %dx%d", res.Bounds(), W, H)
	}
	// The rectangle's red edge.
	red := 0
	for y := int(0.05*H) - 6; y <= int(0.05*H)+6; y++ {
		c := res.RGBAAt(int(0.15*W), y)
		if c.R > 200 && c.G < 90 && c.B < 90 {
			red++
		}
	}
	if red == 0 {
		t.Fatal("rectangle not drawn on the saved image")
	}
	// Pixelated: inside the mosaic, neighbours are equal far more than in stripes.
	same := 0
	for x := int(0.45 * W); x < int(0.55*W); x++ {
		if res.RGBAAt(x, H/2) == res.RGBAAt(x+1, H/2) {
			same++
		}
	}
	if same < 80 {
		t.Fatalf("mosaic not applied: %d equal neighbours of 120", same)
	}
	// Blurred: the stripes are gone to a middle grey.
	c := res.RGBAAt(int(0.82*W), H/2)
	if c.R < 90 || c.R > 180 {
		t.Fatalf("blur not applied: %v", c)
	}
	f2, _ := os.Create(filepath.Join(t.TempDir(), "x.png"))
	_ = png.Encode(f2, res)
	f2.Close()
	if dir := os.Getenv("PICMAN_UI_SHOTS"); dir != "" {
		b, _ := os.ReadFile(out)
		_ = os.WriteFile(filepath.Join(dir, "annotate-saved.png"), b, 0o644)
	}
}
