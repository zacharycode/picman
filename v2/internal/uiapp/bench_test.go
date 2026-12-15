package uiapp

import (
	"os"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func BenchmarkGallery25K_LayoutAdaptive(b *testing.B) {
	root := "/tmp/picman-stress-25000"
	if _, err := os.Stat(root); err != nil {
		b.Skip("stress library not present")
	}
	b.Setenv("HOME", b.TempDir())
	app := NewAppState(root)
	defer app.Close()
	g := app.gallery
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		w := float32(900 + (i % 50))
		g.ensureLayout(w, ViewAdaptive, 160, uint64(i+1), app.visibleIdx)
	}
}

func BenchmarkGallery25K_LayoutMasonry(b *testing.B) {
	root := "/tmp/picman-stress-25000"
	if _, err := os.Stat(root); err != nil {
		b.Skip("stress library not present")
	}
	b.Setenv("HOME", b.TempDir())
	app := NewAppState(root)
	defer app.Close()
	g := app.gallery
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		w := float32(900 + (i % 50))
		g.ensureLayout(w, ViewMasonry, 160, uint64(i+1), app.visibleIdx)
	}
}

func BenchmarkGallery25K_ScrollFrames(b *testing.B) {
	root := "/tmp/picman-stress-25000"
	if _, err := os.Stat(root); err != nil {
		b.Skip("stress library not present")
	}
	b.Setenv("HOME", b.TempDir())
	app := NewAppState(root)
	defer app.Close()
	tester := ui.NewTester(app.View, 1340, 840)
	defer tester.Close()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		tester.Scroll(ui.Point{X: 640, Y: 420}, 0, 120)
		tester.Advance(8 * time.Millisecond)
	}
}

func BenchmarkInspector25K_RapidSelectionSwitch(b *testing.B) {
	root := "/tmp/picman-stress-25000"
	if _, err := os.Stat(root); err != nil {
		b.Skip("stress library not present")
	}
	b.Setenv("HOME", b.TempDir())
	app := NewAppState(root)
	defer app.Close()
	tester := ui.NewTester(app.View, 1340, 840)
	defer tester.Close()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		app.SelectSingle(i % 1000)
		tester.Advance(8 * time.Millisecond)
	}
}

func BenchmarkSidebar25K_FolderSwitch(b *testing.B) {
	root := "/tmp/picman-stress-25000"
	if _, err := os.Stat(root); err != nil {
		b.Skip("stress library not present")
	}
	b.Setenv("HOME", b.TempDir())
	app := NewAppState(root)
	defer app.Close()
	tester := ui.NewTester(app.View, 1340, 840)
	defer tester.Close()
	folders := make([]string, 0, len(app.catalog.Folders))
	for _, f := range app.catalog.Folders {
		folders = append(folders, f.Path)
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		app.activeFolder.Set(folders[i%len(folders)])
		tester.Advance(8 * time.Millisecond)
	}
}

func BenchmarkLightbox25K_RapidStep(b *testing.B) {
	root := "/tmp/picman-stress-25000"
	if _, err := os.Stat(root); err != nil {
		b.Skip("stress library not present")
	}
	b.Setenv("HOME", b.TempDir())
	app := NewAppState(root)
	defer app.Close()
	tester := ui.NewTester(app.View, 1340, 840)
	defer tester.Close()
	app.lightbox.Open(0, ui.Rect{X: 260, Y: 140, W: 180, H: 180})
	tester.Advance(100 * time.Millisecond)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if i%20 < 10 {
			app.lightbox.Step(1)
		} else {
			app.lightbox.Step(-1)
		}
		tester.Advance(8 * time.Millisecond)
	}
}
