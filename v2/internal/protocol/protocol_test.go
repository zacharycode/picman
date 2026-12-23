package protocol

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestKindFromExtIncludesHEICAndVideo(t *testing.T) {
	supported := map[string]AssetKind{
		"a.png":  KindPNG,
		"b.JPG":  KindJPG,
		"c.jpeg": KindJPG,
		"d.webp": KindWebP,
		"e.gif":  KindGIF,
		"f.avif": KindAVIF,
		"g.svg":  KindSVG,
		"h.pdf":  KindPDF,
		"i.heic": KindHEIC,
		"j.HEIF": KindHEIC,
		"k.mp4":  KindMP4,
		"l.MOV":  KindMOV,
		"m.m4v":  KindM4V,
	}
	for name, want := range supported {
		got, ok := KindFromExt(name)
		if !ok || got != want {
			t.Fatalf("KindFromExt(%q) = (%q, %v), want (%q, true)", name, got, ok, want)
		}
	}
	for _, unsupported := range []string{"clip.webm", "movie.mkv", "old.avi", "readme.md", "archive.zip"} {
		if _, ok := KindFromExt(unsupported); ok {
			t.Fatalf("KindFromExt(%q) should be unsupported", unsupported)
		}
	}
}

func TestPreserveUnknownFieldsInFolderMetadataAndSettings(t *testing.T) {
	dir := t.TempDir()

	rawSettings := `{
  "version": 1,
  "folderOrder": ["/Icons", "/Inspiration"],
  "iosCustomFlag": true
}`
	if err := os.MkdirAll(filepath.Join(dir, MetadataDirName), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(LibrarySettingsPath(dir), []byte(rawSettings), 0o644); err != nil {
		t.Fatal(err)
	}

	settings, err := ReadLibrarySettings(dir)
	if err != nil {
		t.Fatal(err)
	}
	settings.FolderOrder = append(settings.FolderOrder, "/Photos")
	if err := WriteLibrarySettings(dir, settings); err != nil {
		t.Fatal(err)
	}

	var roundTripSettings map[string]any
	b, _ := os.ReadFile(LibrarySettingsPath(dir))
	if err := json.Unmarshal(b, &roundTripSettings); err != nil {
		t.Fatal(err)
	}
	if roundTripSettings["iosCustomFlag"] != true {
		t.Fatalf("expected unknown setting iosCustomFlag to be preserved, got %v", roundTripSettings)
	}

	rawFolder := `{
  "version": 1,
  "futureFolderField": "keep-me",
  "assets": {
    "home.png": {
      "favorite": true,
      "tags": ["图标"],
      "customRating": 5
    }
  }
}`
	if err := os.WriteFile(FolderMetadataPath(dir), []byte(rawFolder), 0o644); err != nil {
		t.Fatal(err)
	}
	fm, err := ReadFolderMetadata(dir)
	if err != nil {
		t.Fatal(err)
	}
	entry := fm.Assets["home.png"]
	entry.Note = "主导航图标"
	fm.Assets["home.png"] = entry
	if err := WriteFolderMetadata(dir, fm); err != nil {
		t.Fatal(err)
	}

	var roundTripFolder map[string]any
	fb, _ := os.ReadFile(FolderMetadataPath(dir))
	if err := json.Unmarshal(fb, &roundTripFolder); err != nil {
		t.Fatal(err)
	}
	if roundTripFolder["futureFolderField"] != "keep-me" {
		t.Fatalf("expected futureFolderField preserved, got %v", roundTripFolder)
	}
	assetsMap := roundTripFolder["assets"].(map[string]any)
	homeMap := assetsMap["home.png"].(map[string]any)
	if homeMap["customRating"] != float64(5) || homeMap["note"] != "主导航图标" {
		t.Fatalf("expected customRating=5 and note preserved, got %v", homeMap)
	}
}

func TestCatalogRoundTripAndTraversalGuard(t *testing.T) {
	root := t.TempDir()
	w, h := uint32(1920), uint32(1080)
	input := []CatalogAsset{
		{
			ID:           "Icons/home.png",
			Name:         "home.png",
			Folder:       "/Icons",
			RelativePath: "Icons/home.png",
			Kind:         KindPNG,
			SizeKB:       42,
			Dimensions:   "1920 × 1080",
			Width:        &w,
			Height:       &h,
			Tags:         []string{"图标"},
			Favorite:     true,
			Palette:      []ColorSwatch{{R: 255, G: 120, B: 60, Share: 0.45}},
		},
		{
			ID:           "evil",
			Name:         "passwd",
			RelativePath: "../../etc/passwd",
			Kind:         KindPNG,
		},
	}
	if err := WriteCatalog(root, input); err != nil {
		t.Fatal(err)
	}
	got, ok := ReadCatalog(root)
	if !ok {
		t.Fatalf("ReadCatalog failed")
	}
	if len(got) != 1 || got[0].RelativePath != "Icons/home.png" {
		t.Fatalf("expected 1 sanitized asset, got %+v", got)
	}
	if len(got[0].Palette) != 1 || got[0].Palette[0].R != 255 {
		t.Fatalf("expected palette preserved, got %+v", got[0].Palette)
	}
}
