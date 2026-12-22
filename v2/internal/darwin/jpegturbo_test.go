//go:build darwin

package darwin

import (
	"encoding/binary"
	"image"
	"image/color"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func gradientRGBA(w, h int) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetRGBA(x, y, color.RGBA{R: uint8(x * 255 / w), G: uint8(y * 255 / h), B: uint8((x + 2*y) * 255 / (w + 2*h)), A: 255})
		}
	}
	return img
}

func requireTurbo(t *testing.T) {
	t.Helper()
	if !FastJPEGAvailable() {
		t.Skip("libpicman_jpegdec.dylib not built (scripts/build-codecs.sh)")
	}
}

// Picman's own thumbnails (ImageIO JPEG, sRGB) take the libjpeg-turbo path and
// decode to the same pixels ImageIO produces.
func TestFastJPEGMatchesImageIO(t *testing.T) {
	requireTurbo(t)
	src := gradientRGBA(1080, 720)
	data, err := EncodeImageData(src, ".jpg", 80)
	if err != nil {
		t.Fatal(err)
	}
	fast, err := decodeJPEGFast(data, 0)
	if err != nil {
		t.Fatalf("thumbnail JPEG should take the fast path: %v", err)
	}
	path := filepath.Join(t.TempDir(), "t.jpg")
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
	ref, err := DecodeThumbnail(path, 1080)
	if err != nil {
		t.Fatal(err)
	}
	if fast.Bounds() != ref.Bounds() {
		t.Fatalf("size %v, ImageIO %v", fast.Bounds(), ref.Bounds())
	}
	var sum, worst int
	for i := range fast.Pix {
		d := int(fast.Pix[i]) - int(ref.Pix[i])
		if d < 0 {
			d = -d
		}
		sum += d
		worst = max(worst, d)
	}
	if mean := float64(sum) / float64(len(fast.Pix)); mean > 1.5 || worst > 24 {
		t.Fatalf("pixels differ from ImageIO: mean %.2f, worst %d", mean, worst)
	}
}

// DCT scaling picks the smallest n/8 size still covering the request.
func TestFastJPEGScaledDecode(t *testing.T) {
	requireTurbo(t)
	data, err := EncodeImageData(gradientRGBA(1080, 720), ".jpg", 80)
	if err != nil {
		t.Fatal(err)
	}
	for _, maxPx := range []int{100, 300, 540, 700, 1000, 2000} {
		img, err := decodeJPEGFast(data, maxPx)
		if err != nil {
			t.Fatal(err)
		}
		long := img.Bounds().Dx()
		want := 1080
		for n := 1; n < 8; n++ {
			if (1080*n+7)/8 >= maxPx {
				want = (1080*n + 7) / 8
				break
			}
		}
		if long != want || (maxPx <= 1080 && long < maxPx) {
			t.Fatalf("maxPx %d: long edge %d, want %d", maxPx, long, want)
		}
	}
	// DecodeImageData (the texture cache's entry point) uses it too.
	img, err := DecodeImageData(data, 300)
	if err != nil || img.Bounds().Dx() != 405 {
		t.Fatalf("DecodeImageData: %v %v", img.Bounds(), err)
	}
}

// JPEGs that need colour management or rotation are left to ImageIO.
func TestFastJPEGDeclinesManagedJPEGs(t *testing.T) {
	requireTurbo(t)
	dir := t.TempDir()
	base := filepath.Join(dir, "base.jpg")
	data, err := EncodeImageData(gradientRGBA(400, 300), ".jpg", 80)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(base, data, 0o644); err != nil {
		t.Fatal(err)
	}
	for _, prof := range []string{"AdobeRGB1998.icc", "Display P3.icc"} {
		out := filepath.Join(dir, prof+".jpg")
		if b, err := exec.Command("sips", "-m", "/System/Library/ColorSync/Profiles/"+prof, base, "--out", out).CombinedOutput(); err != nil {
			t.Fatalf("sips: %v %s", err, b)
		}
		if _, err := DecodeJPEGFileFast(out, 0); err == nil {
			t.Fatalf("%s JPEG must go through ImageIO colour management", prof)
		}
		if img, err := DecodeImageData(mustRead(t, out), 0); err != nil || img.Bounds().Dx() != 400 {
			t.Fatalf("%s: ImageIO fallback failed: %v", prof, err)
		}
	}
	// Plain untagged/sRGB JPEG is accepted; one with EXIF orientation 6 is not.
	if !jpegFastSafe(data) {
		t.Fatal("sRGB JPEG should be accepted")
	}
	if jpegFastSafe(withOrientation(data, 6)) {
		t.Fatal("rotated JPEG must go through ImageIO")
	}
	if !jpegFastSafe(withOrientation(data, 1)) {
		t.Fatal("orientation 1 is upright")
	}
	if jpegFastSafe([]byte("\x89PNG\r\n\x1a\n")) {
		t.Fatal("PNG is not a JPEG")
	}
}

func mustRead(t *testing.T, p string) []byte {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// withOrientation inserts an EXIF APP1 segment carrying orientation o.
func withOrientation(jpg []byte, o uint16) []byte {
	tiff := []byte("MM\x00\x2a\x00\x00\x00\x08\x00\x01")
	entry := make([]byte, 12)
	binary.BigEndian.PutUint16(entry[0:], 0x0112)
	binary.BigEndian.PutUint16(entry[2:], 3)
	binary.BigEndian.PutUint32(entry[4:], 1)
	binary.BigEndian.PutUint16(entry[8:], o)
	tiff = append(append(tiff, entry...), 0, 0, 0, 0)
	seg := append([]byte("Exif\x00\x00"), tiff...)
	app1 := []byte{0xFF, 0xE1, byte((len(seg) + 2) >> 8), byte(len(seg) + 2)}
	out := append([]byte{0xFF, 0xD8}, app1...)
	out = append(out, seg...)
	return append(out, jpg[2:]...)
}
