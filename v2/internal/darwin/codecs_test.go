//go:build darwin

package darwin

import (
	"bytes"
	"image"
	"image/color"
	"os"
	"path/filepath"
	"testing"
)

func requireCodecs(t *testing.T) {
	t.Helper()
	if !CodecsAvailable() {
		t.Skip("native codecs not built (scripts/build-codecs.sh)")
	}
}

func testNRGBA(w, h int, alpha bool) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			a := uint8(255)
			if alpha {
				a = uint8((x * 255) / w)
			}
			img.SetNRGBA(x, y, color.NRGBA{R: uint8(x * 7), G: uint8(y * 5), B: uint8((x ^ y) * 3), A: a})
		}
	}
	return img
}

func TestJXLLosslessRoundTrip(t *testing.T) {
	requireCodecs(t)
	for _, alpha := range []bool{false, true} {
		src := testNRGBA(97, 61, alpha)
		data, err := EncodeJXL(src, JXLEncodeOptions{Distance: 0, Effort: 7, Alpha: alpha, Threads: 2})
		if err != nil {
			t.Fatal(err)
		}
		if !IsJXLData(data) {
			t.Fatal("output is not JPEG XL")
		}
		got, _, err := DecodeJXLNative(data, 2)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got.Pix, src.Pix) {
			t.Fatalf("alpha=%v: lossless JPEG XL changed pixels", alpha)
		}
	}
}

func TestJXLLossyKeepsIccOrientationAndSize(t *testing.T) {
	requireCodecs(t)
	icc, err := os.ReadFile("/System/Library/ColorSync/Profiles/Display P3.icc")
	if err != nil {
		t.Skip(err)
	}
	src := testNRGBA(120, 80, false)
	data, err := EncodeJXL(src, JXLEncodeOptions{Distance: 1, Effort: 7, ICC: icc, Orientation: 6, Exif: []byte("MM\x00\x2a\x00\x00\x00\x08\x00\x00\x00\x00\x00\x00"), XMP: []byte("<x:xmpmeta/>"), Threads: 2})
	if err != nil {
		t.Fatal(err)
	}
	w, h, alpha, err := JXLInfo(data)
	if err != nil || w != 80 || h != 120 || alpha {
		t.Fatalf("info %dx%d alpha=%v err=%v; want 80x120 (orientation 6 applied)", w, h, alpha, err)
	}
	native, gotICC, err := DecodeJXLNative(data, 1)
	if err != nil {
		t.Fatal(err)
	}
	if native.Bounds().Dx() != 80 || len(gotICC) == 0 {
		t.Fatalf("native decode %v, icc %d bytes", native.Bounds(), len(gotICC))
	}
	if !bytes.Contains(gotICC, []byte("P3")) && !bytes.Contains(gotICC, []byte("P\x003")) {
		t.Fatalf("ICC profile of the original space not returned (%d bytes)", len(gotICC))
	}
	if srgb, err := DecodeJXL(data, 2); err != nil || srgb.Bounds().Dx() != 80 {
		t.Fatalf("sRGB decode: %v", err)
	}
}

func TestJPEGTranscodeIsReversibleAndSmaller(t *testing.T) {
	requireCodecs(t)
	jpg, err := EncodeImageData(gradientRGBA(1200, 800), ".jpg", 90)
	if err != nil {
		t.Fatal(err)
	}
	data, err := TranscodeJPEGToJXL(jpg, 7, 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(data) >= len(jpg) {
		t.Fatalf("transcode did not shrink: %d -> %d", len(jpg), len(data))
	}
	if !JXLHasJPEGData(data) {
		t.Fatal("transcoded file has no jbrd box")
	}
	back, err := ReconstructJPEG(data)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(back, jpg) {
		t.Fatal("reconstructed JPEG differs from the original")
	}
	// A JPEG XL made from pixels cannot be turned back into a JPEG.
	px, _ := EncodeJXL(testNRGBA(32, 32, false), JXLEncodeOptions{Distance: 1, Effort: 3})
	if _, err := ReconstructJPEG(px); err != ErrNoJPEGData {
		t.Fatalf("want ErrNoJPEGData, got %v", err)
	}
}

func TestWebPLosslessIsExact(t *testing.T) {
	requireCodecs(t)
	src := testNRGBA(90, 50, false)
	data, err := EncodeWebP(src, WebPEncodeOptions{Lossless: true, Level: 6})
	if err != nil {
		t.Fatal(err)
	}
	got, err := DecodeImageData(data, 0)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < len(src.Pix); i++ {
		if got.Pix[i] != src.Pix[i] {
			t.Fatalf("WebP lossless changed byte %d: %d vs %d", i, got.Pix[i], src.Pix[i])
		}
	}
	icc, _ := os.ReadFile("/System/Library/ColorSync/Profiles/sRGB Profile.icc")
	withMeta, err := EncodeWebP(src, WebPEncodeOptions{Lossless: true, Level: 6, ICC: icc, XMP: []byte("<x/>")})
	if err != nil || !bytes.Contains(withMeta, []byte("ICCP")) {
		t.Fatalf("WebP with ICC: %v", err)
	}
}

func TestJpegliEncodes(t *testing.T) {
	requireCodecs(t)
	icc, _ := os.ReadFile("/System/Library/ColorSync/Profiles/Display P3.icc")
	src := testNRGBA(300, 200, false)
	data, err := EncodeJpegli(src, JpegliOptions{Distance: 1, ICC: icc, Exif: []byte("MM\x00\x2a\x00\x00\x00\x08\x00\x00\x00\x00\x00\x00")})
	if err != nil {
		t.Fatal(err)
	}
	img, gotICC, err := DecodeJPEGNative(data)
	if err != nil || img.Bounds().Dx() != 300 {
		t.Fatalf("decode: %v", err)
	}
	if !bytes.Equal(gotICC, icc) {
		t.Fatalf("ICC not kept (%d vs %d bytes)", len(gotICC), len(icc))
	}
}

func TestJXLFilesDecodeEverywhere(t *testing.T) {
	requireCodecs(t)
	data, err := EncodeJXL(testNRGBA(1600, 900, false), JXLEncodeOptions{Distance: 1, Effort: 3})
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "a.jxl")
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
	if w, h, err := ProbeDimensions(path); err != nil || w != 1600 || h != 900 {
		t.Fatalf("probe %dx%d %v", w, h, err)
	}
	th, ow, oh, err := DecodeThumbnailWithMeta(path, 400)
	if err != nil || th.Bounds().Dx() != 400 || th.Bounds().Dy() != 225 || ow != 1600 || oh != 900 {
		t.Fatalf("thumbnail %v orig %dx%d %v", th.Bounds(), ow, oh, err)
	}
	if full, err := DecodeFull(path); err != nil || full.Bounds().Dx() != 1600 {
		t.Fatalf("full: %v", err)
	}
}
