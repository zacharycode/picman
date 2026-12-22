package imaging

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/png"
	"math/rand"
	"os"
	"path/filepath"
	"testing"

	"picman/internal/darwin"
)

func requireCodecs(t *testing.T) {
	t.Helper()
	if !darwin.CodecsAvailable() {
		t.Skip("native codecs not built (scripts/build-codecs.sh)")
	}
}

// photoLike draws smooth gradients with fine noise, so a JPEG of it is large.
func photoLike(w, h int) *image.RGBA {
	r := rand.New(rand.NewSource(1))
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			n := uint8(r.Intn(24))
			img.Pix[y*img.Stride+x*4+0] = uint8(x*200/w) + n
			img.Pix[y*img.Stride+x*4+1] = uint8(y*180/h) + n
			img.Pix[y*img.Stride+x*4+2] = uint8((x+y)*120/(w+h)) + n
			img.Pix[y*img.Stride+x*4+3] = 255
		}
	}
	return img
}

// screenshotLike draws flat panels with text-like strokes.
func screenshotLike(w, h int, alpha bool) image.Image {
	r := rand.New(rand.NewSource(2))
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			c := color.NRGBA{245, 246, 248, 255}
			if x < w/5 {
				c = color.NRGBA{32, 36, 44, 255}
			}
			if (y/14)%3 == 0 && (x/6)%5 != 0 && r.Intn(3) == 0 {
				c = color.NRGBA{uint8(r.Intn(90)), uint8(r.Intn(90)), 120, 255}
			}
			if alpha && y < 40 {
				c.A = uint8(x * 255 / w)
			}
			img.SetNRGBA(x, y, c)
		}
	}
	return img
}

// tiffWithOrientationAndGPS builds a big-endian EXIF block with an
// orientation tag and a GPS IFD holding a latitude.
func tiffWithOrientationAndGPS(orient int) []byte {
	b := &bytes.Buffer{}
	be := binary.BigEndian
	w16 := func(v uint16) { binary.Write(b, be, v) }
	w32 := func(v uint32) { binary.Write(b, be, v) }
	b.WriteString("MM")
	w16(42)
	w32(8)
	// IFD0 at 8: 2 entries
	w16(2)
	w16(0x0112)
	w16(3)
	w32(1)
	w16(uint16(orient))
	w16(0)
	w16(0x8825)
	w16(4)
	w32(1)
	w32(38) // GPS IFD offset
	w32(0)  // next IFD
	// GPS IFD at 38: 1 entry (latitude, 3 rationals at 56)
	w16(1)
	w16(0x0002)
	w16(5)
	w32(3)
	w32(56)
	w32(0)
	for _, v := range []uint32{37, 1, 46, 1, 3000, 100} {
		w32(v)
	}
	return b.Bytes()
}

func withExif(jpeg, tiff []byte) []byte {
	seg := append([]byte("Exif\x00\x00"), tiff...)
	out := []byte{0xFF, 0xD8, 0xFF, 0xE1, byte((len(seg) + 2) >> 8), byte(len(seg) + 2)}
	out = append(out, seg...)
	return append(out, jpeg[2:]...)
}

func writeTemp(t *testing.T, name string, data []byte) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(p, data, 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestCompressJPEGLosslessIsReversible(t *testing.T) {
	requireCodecs(t)
	jpg, err := darwin.EncodeImageData(photoLike(1600, 1200), ".jpg", 92)
	if err != nil {
		t.Fatal(err)
	}
	path := writeTemp(t, "p.jpg", jpg)
	res, err := CompressFile(path, CompressOptions{Mode: CompressLossless})
	if err != nil {
		t.Fatal(err)
	}
	if res.Ext != ".jxl" || len(res.Data) >= len(jpg) || res.W != 1600 || res.H != 1200 {
		t.Fatalf("got %s %d bytes (from %d) %dx%d", res.Ext, len(res.Data), len(jpg), res.W, res.H)
	}
	back, err := darwin.ReconstructJPEG(res.Data)
	if err != nil || !bytes.Equal(back, jpg) {
		t.Fatalf("original JPEG not recoverable: %v", err)
	}
	t.Logf("JPEG lossless: %d -> %d (%.0f%%)", len(jpg), len(res.Data), 100*float64(len(res.Data))/float64(len(jpg)))
}

func TestCompressJPEGLossyKeepsOrientationAndDropsGPS(t *testing.T) {
	requireCodecs(t)
	base, err := darwin.EncodeImageData(photoLike(1600, 1000), ".jpg", 95)
	if err != nil {
		t.Fatal(err)
	}
	jpg := withExif(base, tiffWithOrientationAndGPS(6))
	path := writeTemp(t, "r.jpg", jpg)
	res, err := CompressFile(path, CompressOptions{Mode: CompressHigh, StripGPS: true})
	if err != nil {
		t.Fatal(err)
	}
	if res.W != 1000 || res.H != 1600 {
		t.Fatalf("displayed size %dx%d, want 1000x1600 (rotated)", res.W, res.H)
	}
	if bytes.Contains(res.Data, []byte{0, 0, 0, 37, 0, 0, 0, 1, 0, 0, 0, 46}) {
		t.Fatal("GPS latitude still present")
	}
	if src, _ := os.ReadFile(path); !bytes.Equal(src, jpg) {
		t.Fatal("source file was modified")
	}
	// Display decode applies the orientation once.
	img, err := darwin.DecodeJXL(res.Data, 2)
	if err != nil || img.Bounds().Dx() != 1000 {
		t.Fatalf("decode: %v %v", img.Bounds(), err)
	}
	t.Logf("JPEG high: %d -> %d via %s", len(jpg), len(res.Data), res.Method)
}

func TestCompressPNGLosslessIsExact(t *testing.T) {
	requireCodecs(t)
	for _, alpha := range []bool{false, true} {
		src := screenshotLike(1400, 900, alpha)
		var buf bytes.Buffer
		if err := (&png.Encoder{CompressionLevel: png.BestSpeed}).Encode(&buf, src); err != nil {
			t.Fatal(err)
		}
		path := writeTemp(t, "s.png", buf.Bytes())
		res, err := CompressFile(path, CompressOptions{Mode: CompressLossless})
		if err != nil {
			t.Fatal(err)
		}
		want := toNRGBA(src)
		var got *image.NRGBA
		if res.Ext == ".jxl" {
			got, _, err = darwin.DecodeJXLNative(res.Data, 2)
		} else {
			var rgba *image.RGBA
			rgba, err = darwin.DecodeImageDataImageIO(res.Data, 0)
			if err == nil && !alpha {
				got = toNRGBA(rgba)
			}
		}
		if err != nil {
			t.Fatal(err)
		}
		if got != nil && !bytes.Equal(got.Pix, want.Pix) {
			t.Fatalf("alpha=%v %s: pixels changed", alpha, res.Ext)
		}
		t.Logf("PNG lossless alpha=%v: %d -> %d via %s", alpha, buf.Len(), len(res.Data), res.Method)
	}
}

func TestCompressLossyDownscale(t *testing.T) {
	requireCodecs(t)
	jpg, _ := darwin.EncodeImageData(photoLike(2400, 1600), ".jpg", 92)
	path := writeTemp(t, "big.jpg", jpg)
	res, err := CompressFile(path, CompressOptions{Mode: CompressSmall, MaxEdge: 1200})
	if err != nil {
		t.Fatal(err)
	}
	if res.W != 1200 || res.H != 800 {
		t.Fatalf("downscaled to %dx%d, want 1200x800", res.W, res.H)
	}
}

func TestCompressSkips(t *testing.T) {
	requireCodecs(t)
	small, _ := darwin.EncodeImageData(photoLike(200, 150), ".jpg", 80)
	if _, err := CompressFile(writeTemp(t, "small.jpg", small), CompressOptions{Mode: CompressHigh}); !IsSkip(err) {
		t.Fatalf("small file: want skip, got %v", err)
	}
	if _, err := CompressFile(writeTemp(t, "x.webp", make([]byte, 200<<10)), CompressOptions{Mode: CompressHigh}); !IsSkip(err) {
		t.Fatalf("webp: want skip, got %v", err)
	}
}

func TestStripExifGPS(t *testing.T) {
	tiff := tiffWithOrientationAndGPS(1)
	if !stripExifGPS(tiff) {
		t.Fatal("GPS not found")
	}
	if bytes.Contains(tiff, []byte{0, 0, 0, 37, 0, 0, 0, 1}) {
		t.Fatal("latitude not erased")
	}
	if o, _ := exifOrientationTag(tiff); o != 1 {
		t.Fatal("IFD0 damaged")
	}
	if o, _ := exifOrientationTag(withExifOrientation(tiffWithOrientationAndGPS(8), 1)); o != 1 {
		t.Fatal("orientation not rewritten")
	}
}
