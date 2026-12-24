package uiapp

import (
	"fmt"
	"image/color"
	"path/filepath"
	"testing"
	"time"

	"picman/internal/darwin"
	"picman/internal/library"
)

// TestStorageFindsWhatToShrink: the storage page tells the space by format,
// finds the large and oversized images, lists the largest first, opens them
// in the grid as a storage view and in the compression dialog set up for
// them.
func TestStorageFindsWhatToShrink(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	root := t.TempDir()
	// Bigger pictures make bigger files.
	sizes := []int{40, 900, 300, 2200, 120}
	for i, w := range sizes {
		createTestPNG(t, filepath.Join(root, fmt.Sprintf("p%d.png", i)), w, w*3/4, color.RGBA{uint8(40 * i), 120, 200, 255})
	}
	a, v := openTestLibrary(t, root, len(sizes))
	defer a.Close()
	defer func() { _, _ = a.ensureExtension() }()
	defer v.Close()
	// Image sizes are known once the thumbnails are made.
	a.StartThumbnailGeneration(false, false)
	for i := 0; i < 200 && a.thumbRunning.Peek(); i++ {
		v.Advance(50 * time.Millisecond)
		time.Sleep(10 * time.Millisecond)
	}

	c := a.catalog
	var total int64
	for i := range c.Assets {
		total += assetBytes(&c.Assets[i])
	}
	rep := storageReportOf(c, 1, 1000)
	if rep.total != total || rep.count != len(sizes) {
		t.Fatalf("report total %d of %d, want %d of %d", rep.total, rep.count, total, len(sizes))
	}
	if rep.kinds[1].name != "PNG" || rep.kinds[1].count != len(sizes) || rep.kinds[1].bytes != total {
		t.Fatalf("PNG share %+v", rep.kinds[1])
	}
	if len(rep.png.idxs) != len(sizes) || len(rep.large.idxs) != len(sizes) {
		t.Fatalf("png %d large %d", len(rep.png.idxs), len(rep.large.idxs))
	}
	// Only the 2200 px image is longer than 1000 px.
	if len(rep.huge.idxs) != 1 || c.Assets[rep.huge.idxs[0]].Width != 2200 {
		t.Fatalf("huge %v", rep.huge.idxs)
	}
	for k := 1; k < len(rep.top); k++ {
		if assetBytes(&c.Assets[rep.top[k-1]]) < assetBytes(&c.Assets[rep.top[k]]) {
			t.Fatal("the largest files are not largest first")
		}
	}

	// A storage view: only those kept, the largest first, the bar showing.
	a.ShowStorageView("宽于 200 px", func(r *library.AssetRecord) bool { return r.Width > 200 })
	v.Advance(50 * time.Millisecond)
	if len(a.visibleIdx) != 3 {
		t.Fatalf("view shows %d, want 3", len(a.visibleIdx))
	}
	for k := 1; k < len(a.visibleIdx); k++ {
		if assetBytes(&c.Assets[a.visibleIdx[k-1]]) < assetBytes(&c.Assets[a.visibleIdx[k]]) {
			t.Fatal("the view is not largest first")
		}
	}
	if _, ok := v.Find("空间视图"); !ok {
		t.Fatal("no storage view bar")
	}
	capturePage(t, v, "go-storage-view")
	// Another section leaves the view.
	a.navSection.Set(NavFavorites)
	v.Advance(50 * time.Millisecond)
	a.navSection.Set(NavLibrary)
	v.Advance(50 * time.Millisecond)
	if a.storage().view.Peek() != nil || len(a.visibleIdx) != len(sizes) {
		t.Fatalf("view kept after leaving: %d shown", len(a.visibleIdx))
	}

	if !darwin.CodecsAvailable() {
		return // the dialog needs the native codecs
	}
	// Oversized images open in the dialog set to shrink them.
	a.openCompressPreset("超大", rep.huge.idxs, 1, 1000)
	if a.activeModal.Peek() != ModalCompress || len(a.compress.targets) != 1 {
		t.Fatalf("compress dialog %q with %d targets", a.activeModal.Peek(), len(a.compress.targets))
	}
	if o := a.compress.options(); o.MaxEdge != 1000 || a.compress.mode.Peek() != 1 {
		t.Fatalf("options %+v mode %d", o, a.compress.mode.Peek())
	}
	a.closeDialog()
	// PNGs convert losslessly, not shrunk.
	a.openCompressPreset("PNG", rep.png.idxs, 0, 0)
	if o := a.compress.options(); o.MaxEdge != 0 || a.compress.mode.Peek() != 0 || len(a.compress.targets) != len(sizes) {
		t.Fatalf("PNG options %+v mode %d targets %d", o, a.compress.mode.Peek(), len(a.compress.targets))
	}
	a.closeDialog()
}
