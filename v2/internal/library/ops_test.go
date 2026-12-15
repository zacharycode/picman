package library

import (
	"os"
	"path/filepath"
	"testing"

	"picman/internal/protocol"
)

func TestFileFirstMutationsMoveRenameTrashRestore(t *testing.T) {
	root := t.TempDir()
	iconsDir := filepath.Join(root, "Icons")
	if err := os.MkdirAll(iconsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(iconsDir, "home.png"), []byte("png-bytes"), 0o644); err != nil {
		t.Fatal(err)
	}

	cat, err := ScanDirectory(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(cat.Assets) != 1 {
		t.Fatalf("expected 1 asset, got %d", len(cat.Assets))
	}

	// Favorite + Tag + Note -> .picman.folder.json
	if err := cat.SetFavorite(0, true); err != nil {
		t.Fatal(err)
	}
	if err := cat.AddTag(0, "⭐ 界面"); err != nil {
		t.Fatal(err)
	}
	if err := cat.SetNote(0, "主导航图标"); err != nil {
		t.Fatal(err)
	}

	// Rename asset and verify metadata migrated
	if err := cat.RenameAsset(0, "nav-home"); err != nil {
		t.Fatal(err)
	}
	if cat.Assets[0].Name != "nav-home.png" {
		t.Fatalf("expected nav-home.png, got %s", cat.Assets[0].Name)
	}
	fm, err := protocol.ReadFolderMetadata(iconsDir)
	if err != nil {
		t.Fatal(err)
	}
	if !fm.Assets["nav-home.png"].Favorite || fm.Assets["nav-home.png"].Note != "主导航图标" {
		t.Fatalf("metadata not migrated on rename: %+v", fm.Assets)
	}

	// Create folder and move asset
	if _, err := cat.CreateFolder("/", "Archive"); err != nil {
		t.Fatal(err)
	}
	if moved, err := cat.MoveAssets([]int{0}, "/Archive"); err != nil || moved != 1 {
		t.Fatalf("MoveAssets failed: moved=%d err=%v", moved, err)
	}
	if cat.Assets[0].Folder != "/Archive" {
		t.Fatalf("expected /Archive, got %s", cat.Assets[0].Folder)
	}

	// Move to trash & restore
	trashed, err := cat.MoveToTrash([]int{0})
	if err != nil || len(trashed) != 1 {
		t.Fatalf("MoveToTrash failed: %v", err)
	}
	if len(cat.Assets) != 0 {
		t.Fatalf("expected 0 active assets after trash, got %d", len(cat.Assets))
	}

	restored, err := cat.RestoreFromTrash([]string{trashed[0].ID})
	if err != nil || restored != 1 {
		t.Fatalf("RestoreFromTrash failed: restored=%d err=%v", restored, err)
	}
	if len(cat.Assets) != 1 || !cat.Assets[0].Favorite || cat.Assets[0].Note != "主导航图标" {
		t.Fatalf("restored asset lost metadata: %+v", cat.Assets)
	}

	// Collect pasted bytes into /Inbox
	idx, err := cat.CollectImageBytes([]byte("fake-png"), "shot.png", "https://example.com", "/Inbox")
	if err != nil || idx < 0 {
		t.Fatalf("CollectImageBytes failed: %v", err)
	}
	if len(cat.Assets) != 2 {
		t.Fatalf("expected 2 assets after collect, got %d", len(cat.Assets))
	}
}
