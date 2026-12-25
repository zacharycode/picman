package uiapp

import (
	"fmt"
	"image/color"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// TestStorageAnalysis: the analysis breaks the space down by folder, format
// and year, lists the largest files ten at a time with more on request,
// counts the space identical copies waste, and opens any row in the grid.
func TestStorageAnalysis(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	root := t.TempDir()
	old := time.Date(2023, 5, 1, 12, 0, 0, 0, time.Local)
	write := func(rel string, w int, c color.RGBA, when time.Time) string {
		p := filepath.Join(root, rel)
		os.MkdirAll(filepath.Dir(p), 0o755)
		createTestPNG(t, p, w, w*3/4, c)
		os.Chtimes(p, when, when)
		return p
	}
	// Work: three big pictures from 2023; Inbox: many small ones from now.
	for i := range 3 {
		write(fmt.Sprintf("Work/big%d.png", i), 1400+200*i, color.RGBA{uint8(60 * i), 90, 200, 255}, old)
	}
	now := time.Now()
	var first string
	for i := range 22 {
		p := write(fmt.Sprintf("Inbox/s%02d.png", i), 60+i, color.RGBA{200, uint8(9 * i), 40, 255}, now)
		if i == 0 {
			first = p
		}
	}
	// An identical copy of one small picture.
	data, err := os.ReadFile(first)
	if err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(root, "Inbox", "s00 copy.png"), data, 0o644)
	os.Chtimes(filepath.Join(root, "Inbox", "s00 copy.png"), now, now)
	const files = 3 + 22 + 1

	a, v := openTestLibrary(t, root, files)
	defer a.Close()
	defer v.Close()
	c := a.catalog

	rep := storageReportOf(c, 1<<20, 4000)
	if len(rep.top) != files {
		t.Fatalf("largest list has %d of %d files", len(rep.top), files)
	}
	if len(rep.folders) != 2 || !strings.EqualFold(rep.folders[0].key, "/Work") || rep.folders[0].count != 3 {
		t.Fatalf("folders %+v, want Work first with 3", rep.folders)
	}
	if len(rep.years) != 2 || rep.years[1].key != "2023" || rep.years[1].count != 3 || rep.years[0].key != now.Format("2006") {
		t.Fatalf("years %+v", rep.years)
	}
	var sum int64
	for _, f := range rep.folders {
		sum += f.bytes
	}
	if sum != rep.total {
		t.Fatalf("folders add up to %d, total %d", sum, rep.total)
	}

	// Duplicates: the copy is counted once its search has run.
	if ready, _, _, _ := a.duplicateSpace(); ready {
		t.Fatal("duplicates ready before a search")
	}
	a.startDuplicateSearch()
	for i := 0; i < 200 && a.dupRunning.Peek(); i++ {
		v.Advance(20 * time.Millisecond)
		time.Sleep(10 * time.Millisecond)
	}
	ready, exact, _, reclaim := a.duplicateSpace()
	if !ready || exact != 1 || reclaim != int64(len(data)) {
		t.Fatalf("duplicates ready %v exact %d reclaim %d, want 1 group of %d", ready, exact, reclaim, len(data))
	}

	// The settings page: ten of the largest files, then more.
	a.settingsTab.Set("library")
	a.activeModal.Set(ModalSettings)
	v.Advance(80 * time.Millisecond)
	smallest := c.Assets[rep.top[len(rep.top)-1]].Name
	if _, ok := v.Find("最大的文件 " + smallest); ok {
		t.Fatal("the smallest file is listed before 显示更多")
	}
	more := fmt.Sprintf("显示更多（还有 %d 个）", files-storageTopN)
	scrollTo(t, v, more)
	if err := v.Click(more); err != nil {
		t.Fatal(err)
	}
	v.Advance(50 * time.Millisecond)
	if _, ok := v.Find("最大的文件 " + smallest); !ok {
		t.Fatal("显示更多 did not list the rest")
	}
	scrollTo(t, v, "分析方式")
	capturePage(t, v, "go-storage-analysis")

	// By folder: Work opens its three files in the grid, the largest first.
	scrollTo(t, v, "按文件夹")
	if err := v.Click("按文件夹"); err != nil {
		t.Fatal(err)
	}
	v.Advance(50 * time.Millisecond)
	capturePage(t, v, "go-storage-folders")
	scrollTo(t, v, "文件夹 "+folderTitle(rep.folders[0].key))
	if err := v.Click("文件夹 " + folderTitle(rep.folders[0].key)); err != nil {
		t.Fatal(err)
	}
	v.Advance(50 * time.Millisecond)
	if a.activeModal.Peek() != ModalNone || len(a.visibleIdx) != 3 {
		t.Fatalf("folder row: modal %q, %d shown", a.activeModal.Peek(), len(a.visibleIdx))
	}

	// By year: 2023 holds the Work pictures.
	a.settingsTab.Set("library")
	a.activeModal.Set(ModalSettings)
	a.storage().tab.Set(storageTabs[3])
	v.Advance(80 * time.Millisecond)
	scrollTo(t, v, "年份 2023 年")
	if err := v.Click("年份 2023 年"); err != nil {
		t.Fatal(err)
	}
	v.Advance(50 * time.Millisecond)
	if len(a.visibleIdx) != 3 {
		t.Fatalf("2023 shows %d, want 3", len(a.visibleIdx))
	}
}

// scrollTo scrolls the settings pane until the element labeled label sits
// in the middle of the window.
func scrollTo(t *testing.T, v *ui.Tester, label string) {
	t.Helper()
	pane, ok := v.Find("设置面板")
	if !ok {
		t.Fatal("no settings panel")
	}
	at := ui.Point{X: pane.X + pane.W - 120, Y: pane.Y + pane.H/2}
	for range 40 {
		r, ok := v.Find(label)
		if !ok {
			t.Fatalf("no %q", label)
		}
		mid := r.Y + r.H/2
		if mid > pane.Y+80 && mid < pane.Y+pane.H-80 {
			return
		}
		dy := float32(120)
		if mid < pane.Y+80 {
			dy = -120
		}
		v.Scroll(at, 0, dy)
		v.Advance(30 * time.Millisecond)
	}
	t.Fatalf("could not scroll to %q", label)
}
