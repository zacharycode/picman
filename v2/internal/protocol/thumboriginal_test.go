package protocol

import "testing"

// Existing real thumbnails of originals that are now shown directly are
// dropped on load (to be replaced by the marker); photos keep theirs; marker
// entries (1 KB) are kept, so nothing is regenerated twice.
func TestLoadDropsThumbnailsOfOriginalsShownDirectly(t *testing.T) {
	root := t.TempDir()
	defer CloseThumbPack(root)
	pack := OpenThumbPack(root)
	mk := func(id string, kind AssetKind, w, h uint32, bytes int64, thumbKB uint64, blob []byte, tw, th uint32) CatalogAsset {
		if err := pack.Put(id, blob, tw, th); err != nil {
			t.Fatal(err)
		}
		uri := PackThumbURI(id)
		return CatalogAsset{ID: id, Name: id, RelativePath: id, Kind: kind, Bytes: bytes, Width: &w, Height: &h,
			ThumbnailReady: true, ThumbnailPath: &uri, ThumbnailWidth: &tw, ThumbnailHeight: &th, ThumbnailSizeKB: &thumbKB}
	}
	jpegBlob := make([]byte, 90<<10)
	input := []CatalogAsset{
		mk("small.jpg", KindJPG, 800, 600, 120<<10, 90, jpegBlob, 800, 600),
		mk("photo.jpg", KindJPG, 4000, 3000, 3<<20, 95, jpegBlob, 960, 720),
		mk("marker.jpg", KindJPG, 800, 600, 120<<10, 1, ThumbOriginalMarker, 800, 600),
	}
	if err := WriteCatalog(root, input); err != nil {
		t.Fatal(err)
	}
	got, ok := ReadCatalog(root)
	if !ok || len(got) != 3 {
		t.Fatalf("read: %v %d", ok, len(got))
	}
	want := map[string]bool{"small.jpg": false, "photo.jpg": true, "marker.jpg": true}
	for _, a := range got {
		if a.ThumbnailReady != want[a.ID] {
			t.Errorf("%s: ready=%v want %v", a.ID, a.ThumbnailReady, want[a.ID])
		}
	}
}
