package uiapp

import (
	"bytes"
	"image"
	"math/rand"
	"os"
	"path/filepath"
	"testing"

	"picman/internal/darwin"
	"picman/internal/protocol"
)

func noisyPhoto(w, h int) *image.RGBA {
	r := rand.New(rand.NewSource(3))
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for i := 0; i < len(img.Pix); i += 4 {
		x, y := (i/4)%w, (i/4)/w
		n := uint8(r.Intn(28))
		img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = uint8(x*200/w)+n, uint8(y*180/h)+n, 90+n, 255
	}
	return img
}

func TestCompressFolderUndoAndExport(t *testing.T) {
	if !darwin.CodecsAvailable() {
		t.Skip("native codecs not built")
	}
	app, tester, root := newFeatureApp(t)
	jpg, err := darwin.EncodeImageData(noisyPhoto(1600, 1200), ".jpg", 92)
	if err != nil {
		t.Fatal(err)
	}
	photo := filepath.Join(root, "Shots", "photo.jpg")
	if err := os.WriteFile(photo, jpg, 0o644); err != nil {
		t.Fatal(err)
	}
	app.RescanCurrentLibrary()
	waitUntil(t, tester, func() bool { return app.catalog.FindIndexByID("Shots/photo.jpg") >= 0 })
	selectByName(t, app, "photo.jpg")
	app.AddTagToSelected("风景")

	// High quality: the JPEG becomes a smaller JPEG XL; the tiny PNGs are skipped.
	app.OpenCompressFolder("/Shots")
	if app.activeModal.Peek() != ModalCompress || len(app.compress.targets) != 4 {
		t.Fatalf("dialog: modal=%q targets=%d", app.activeModal.Peek(), len(app.compress.targets))
	}
	app.compress.mode.Set(1)
	app.StartCompression()
	waitUntil(t, tester, func() bool { return app.activeModal.Peek() == ModalCompressReport })
	cs := app.compress
	if cs.done != 1 || cs.newBytes >= cs.oldBytes || len(cs.failures) != 0 {
		t.Fatalf("report: done=%d %d->%d failures=%v skips=%v", cs.done, cs.oldBytes, cs.newBytes, cs.failures, cs.skips)
	}
	i := app.catalog.FindIndexByID("Shots/photo.jxl")
	if i < 0 {
		t.Fatal("photo.jxl not in the library")
	}
	if r := app.catalog.Assets[i]; r.Kind != protocol.KindJXL || len(r.Tags) != 1 || r.Width != 1600 {
		t.Fatalf("record: %+v", r)
	}
	if _, err := os.Stat(photo); !os.IsNotExist(err) {
		t.Fatal("original still in the folder")
	}

	app.UndoCompression()
	if b, err := os.ReadFile(photo); err != nil || !bytes.Equal(b, jpg) {
		t.Fatalf("undo did not restore the original: %v", err)
	}
	if app.catalog.FindIndexByID("Shots/photo.jxl") >= 0 {
		t.Fatal("compressed copy still listed after undo")
	}
	if r := app.catalog.Assets[app.catalog.FindIndexByID("Shots/photo.jpg")]; len(r.Tags) != 1 {
		t.Fatalf("tags lost on undo: %+v", r.Tags)
	}

	// Lossless, then export as JPG: the original JPEG comes back byte for byte.
	app.OpenCompressFolder("/Shots")
	app.compress.mode.Set(0)
	app.StartCompression()
	waitUntil(t, tester, func() bool { return app.activeModal.Peek() == ModalCompressReport })
	app.closeDialog()
	selectByName(t, app, "photo.jxl")
	out := t.TempDir()
	app.exportTo(out, "JPG", 0, 90)
	waitUntil(t, tester, func() bool { return !app.batchRunning.Peek() })
	if b, err := os.ReadFile(filepath.Join(out, "photo.jpg")); err != nil || !bytes.Equal(b, jpg) {
		t.Fatalf("exported JPG differs from the original: %v", err)
	}

	// Freeing space deletes the originals from the trash for good.
	items, _ := protocol.ReadTrash(root)
	if len(items) != 1 || items[0].ReplacedBy != "Shots/photo.jxl" {
		t.Fatalf("trash: %+v", items)
	}
	app.FreeCompressedOriginals()
	if items, _ := protocol.ReadTrash(root); len(items) != 0 {
		t.Fatalf("originals still in the trash: %+v", items)
	}
	if _, err := os.Stat(items[0].TrashFilePath); !os.IsNotExist(err) {
		t.Fatal("original file not deleted")
	}
}
