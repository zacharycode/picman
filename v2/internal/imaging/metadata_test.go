package imaging

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/jpeg"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"picman/internal/darwin"
)

// buildExifJPEG writes a w×h JPEG whose APP1 carries Make, Orientation and DateTimeOriginal.
func buildExifJPEG(t *testing.T, path string, w, h int, orientation uint16) {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.Set(x, y, color.RGBA{uint8(x * 255 / w), uint8(y * 255 / h), 90, 255})
		}
	}
	var raw bytes.Buffer
	if err := jpeg.Encode(&raw, img, &jpeg.Options{Quality: 90}); err != nil {
		t.Fatal(err)
	}

	le := binary.BigEndian
	var tiff bytes.Buffer
	tiff.WriteString("MM")
	binary.Write(&tiff, le, uint16(42))
	binary.Write(&tiff, le, uint32(8))
	make_ := "PicmanCam\x00"
	date := "2024:05:06 07:08:09\x00"
	// IFD0: 3 entries
	ifd0 := 8
	ifd0Size := 2 + 3*12 + 4
	makeOff := ifd0 + ifd0Size
	exifOff := makeOff + len(make_)
	exifSize := 2 + 1*12 + 4
	dateOff := exifOff + exifSize
	entry := func(tag, typ uint16, count, val uint32) {
		binary.Write(&tiff, le, tag)
		binary.Write(&tiff, le, typ)
		binary.Write(&tiff, le, count)
		binary.Write(&tiff, le, val)
	}
	binary.Write(&tiff, le, uint16(3))
	entry(0x010F, 2, uint32(len(make_)), uint32(makeOff))
	entry(0x0112, 3, 1, uint32(orientation)<<16)
	entry(0x8769, 4, 1, uint32(exifOff))
	binary.Write(&tiff, le, uint32(0))
	tiff.WriteString(make_)
	binary.Write(&tiff, le, uint16(1))
	entry(0x9003, 2, uint32(len(date)), uint32(dateOff))
	binary.Write(&tiff, le, uint32(0))
	tiff.WriteString(date)

	app1 := append([]byte("Exif\x00\x00"), tiff.Bytes()...)
	var out bytes.Buffer
	b := raw.Bytes()
	out.Write(b[:2]) // SOI
	out.Write([]byte{0xFF, 0xE1})
	binary.Write(&out, binary.BigEndian, uint16(len(app1)+2))
	out.Write(app1)
	out.Write(b[2:])
	if err := os.WriteFile(path, out.Bytes(), 0644); err != nil {
		t.Fatal(err)
	}
}

func sipsValue(t *testing.T, key, path string) string {
	t.Helper()
	out, err := exec.Command("sips", "-g", key, path).Output()
	if err != nil {
		t.Fatalf("sips: %v", err)
	}
	for _, line := range strings.Split(string(out), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, key+":") {
			return strings.TrimSpace(strings.TrimPrefix(line, key+":"))
		}
	}
	return ""
}

func TestRotateJPEGIsLosslessAndKeepsExif(t *testing.T) {
	p := filepath.Join(t.TempDir(), "photo.jpg")
	buildExifJPEG(t, p, 64, 32, 1)
	if sipsValue(t, "make", p) != "PicmanCam" {
		t.Fatalf("fixture is missing EXIF make")
	}
	before, _ := os.ReadFile(p)

	w, h, err := RotateFile(p, 1)
	if err != nil {
		t.Fatal(err)
	}
	if w != 32 || h != 64 {
		t.Fatalf("expected 32x64 after rotate, got %dx%d", w, h)
	}
	if o, _ := darwin.ReadOrientation(p); o != 6 {
		t.Fatalf("expected orientation 6, got %d", o)
	}
	if got := sipsValue(t, "make", p); got != "PicmanCam" {
		t.Fatalf("EXIF make lost after rotate: %q", got)
	}
	if data, _ := os.ReadFile(p); !bytes.Contains(data, []byte("2024:05:06 07:08:09")) {
		t.Fatalf("EXIF DateTimeOriginal lost after rotate")
	}
	// Three more turns return to the original orientation without touching pixels.
	for range 3 {
		if _, _, err := RotateFile(p, 1); err != nil {
			t.Fatal(err)
		}
	}
	if o, _ := darwin.ReadOrientation(p); o != 1 {
		t.Fatalf("expected orientation 1 after full turn, got %d", o)
	}
	after, _ := os.ReadFile(p)
	if !bytes.Equal(scanData(before), scanData(after)) {
		t.Fatalf("compressed image data changed: rotation was not lossless")
	}
}

// scanData returns the entropy-coded segment (from SOS to EOI) of a JPEG.
func scanData(b []byte) []byte {
	i := bytes.Index(b, []byte{0xFF, 0xDA})
	if i < 0 {
		return nil
	}
	return b[i:]
}

func TestProcessFileKeepsExif(t *testing.T) {
	p := filepath.Join(t.TempDir(), "photo.jpg")
	buildExifJPEG(t, p, 400, 200, 6) // stored landscape, displayed portrait 200x400
	w, h, err := ProcessFile(p, BatchOptions{ResizeMode: ResizeMaxEdge, MaxEdge: 100, Quality: 80})
	if err != nil {
		t.Fatal(err)
	}
	if w != 50 || h != 100 {
		t.Fatalf("expected upright 50x100, got %dx%d", w, h)
	}
	if o, _ := darwin.ReadOrientation(p); o != 1 {
		t.Fatalf("pixels are upright, orientation must be reset to 1, got %d", o)
	}
	if got := sipsValue(t, "make", p); got != "PicmanCam" {
		t.Fatalf("EXIF make lost after batch: %q", got)
	}
	if data, _ := os.ReadFile(p); !bytes.Contains(data, []byte("2024:05:06 07:08:09")) {
		t.Fatalf("EXIF DateTimeOriginal lost after batch")
	}
}

func TestRotateOrientationGroup(t *testing.T) {
	for o := 1; o <= 8; o++ {
		if RotateOrientation(o, 4) != o {
			t.Fatalf("four turns must be identity for %d", o)
		}
	}
	if RotateOrientation(1, 1) != 6 || RotateOrientation(1, 3) != 8 || RotateOrientation(2, 1) != 7 {
		t.Fatalf("unexpected orientation mapping")
	}
}
