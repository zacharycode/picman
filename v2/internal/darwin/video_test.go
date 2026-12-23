//go:build darwin

package darwin

import (
	"image/png"
	"os"
	"path/filepath"
	"testing"
)

func TestVideoProbe(t *testing.T) {
	dir := os.Getenv("PICMAN_VIDEO_DIR")
	if dir == "" {
		t.Skip("PICMAN_VIDEO_DIR not set")
	}
	files, _ := filepath.Glob(filepath.Join(dir, "*"))
	for _, f := range files {
		w, h, d, err := VideoInfo(f)
		img, err2 := DecodeThumbnail(f, 320)
		if img != nil && filepath.Base(f) == "a.mp4" {
			o, _ := os.Create(filepath.Join(os.TempDir(), "picman-a-poster.png"))
			_ = png.Encode(o, img)
			o.Close()
		}
		ib := ""
		if img != nil {
			ib = img.Bounds().String()
			c := img.RGBAAt(img.Bounds().Dx()/2, img.Bounds().Dy()/2)
			ib += " center=" + string(rune('0'+c.R/26)) + string(rune('0'+c.G/26)) + string(rune('0'+c.B/26))
		}
		t.Logf("%s: %dx%d %v err=%v | thumb %s err=%v", filepath.Base(f), w, h, d, err, ib, err2)
	}
}
