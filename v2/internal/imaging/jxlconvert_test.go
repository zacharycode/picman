package imaging

import (
	"bytes"
	"image/png"
	"testing"

	"picman/internal/darwin"
)

func TestJXLToJPEGRoundTrip(t *testing.T) {
	requireCodecs(t)
	jpg, _ := darwin.EncodeImageData(photoLike(1200, 900), ".jpg", 90)
	jpg = withExif(jpg, tiffWithOrientationAndGPS(1))
	path := writeTemp(t, "a.jpg", jpg)
	jxl, err := ConvertToJXL(path, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	back, err := JXLToJPEG(jxl, 0, 1)
	if err != nil || !bytes.Equal(back, jpg) {
		t.Fatalf("JPEG -> JXL -> JPEG not byte-exact: %v", err)
	}
	// Downscaling cannot reuse the stored JPEG: jpegli encodes it.
	small, err := JXLToJPEG(jxl, 600, 1)
	if err != nil {
		t.Fatal(err)
	}
	img, err := darwin.DecodeImageData(small, 0)
	if err != nil || img.Bounds().Dx() != 600 || img.Bounds().Dy() != 450 {
		t.Fatalf("downscaled JPEG %v %v", img.Bounds(), err)
	}
}

func TestPixelJXLToJPEGKeepsExifAndFlattens(t *testing.T) {
	requireCodecs(t)
	var buf bytes.Buffer
	png.Encode(&buf, screenshotLike(800, 500, true))
	path := writeTemp(t, "s.png", buf.Bytes())
	jxl, err := ConvertToJXL(path, 0, 1)
	if err != nil {
		t.Fatal(err)
	}
	if !darwin.IsJXLData(jxl) {
		t.Fatal("not JPEG XL")
	}
	jpg, err := JXLToJPEG(jxl, 0, 1)
	if err != nil {
		t.Fatal(err)
	}
	img, err := darwin.DecodeImageData(jpg, 0)
	if err != nil || img.Bounds().Dx() != 800 {
		t.Fatalf("decode %v", err)
	}
	// The transparent top-left corner became white.
	if p := img.RGBAAt(1, 1); p.R < 240 || p.G < 240 || p.B < 240 {
		t.Fatalf("transparent pixel flattened to %v, want white", p)
	}

	exif := tiffWithOrientationAndGPS(6)
	enc, err := darwin.EncodeJXL(toNRGBA(screenshotLike(64, 32, false)), darwin.JXLEncodeOptions{Distance: 1, Effort: 3, Orientation: 6, Exif: withExifOrientation(exif, 1), XMP: []byte("<x:xmpmeta/>")})
	if err != nil {
		t.Fatal(err)
	}
	gotExif, gotXMP := jxlBoxes(enc)
	if string(gotXMP) != "<x:xmpmeta/>" || len(gotExif) != len(exif) {
		t.Fatalf("boxes: exif %d bytes xmp %q", len(gotExif), gotXMP)
	}
	out, err := JXLToJPEG(enc, 0, 1)
	if err != nil {
		t.Fatal(err)
	}
	if img, err := darwin.DecodeImageData(out, 0); err != nil || img.Bounds().Dx() != 32 || img.Bounds().Dy() != 64 {
		t.Fatalf("rotated JPEG %v %v (orientation applied once)", img.Bounds(), err)
	}
}

func TestJpegliDistance(t *testing.T) {
	if d := JpegliDistance(90); d < 0.99 || d > 1.01 {
		t.Fatalf("q90 -> %v", d)
	}
}
