package uiapp

import (
	"github.com/egoist/mygo/ui"
	"image/color"
	"path/filepath"
	"testing"
	"time"
)

func TestCompatibilitySelection(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	d := t.TempDir()
	for _, f := range []string{"a.png", "b.png"} {
		createTestPNG(t, filepath.Join(d, f), 50, 100, color.RGBA{R: 255, A: 255})
	}
	a := NewAppState(d)
	defer a.Close()
	tester := ui.NewTester(a.View, 1340, 840)
	defer tester.Close()
	a.SelectSingle(0)
	tester.Advance(32 * time.Millisecond)
	prev, _ := a.PrimaryAsset()
	t.Logf("selected before sort: %s", prev.Name)
	a.sortDesc.Set(true)
	tester.Advance(32 * time.Millisecond)
	next, _ := a.PrimaryAsset()
	if next == nil || next.ID != prev.ID {
		t.Errorf("selected after sort: %v; selection targets: %v", next, a.SelectedFilePaths())
	}
}
