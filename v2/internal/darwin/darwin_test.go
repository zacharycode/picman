//go:build darwin

package darwin

import (
	"image"
	"image/color"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func writeSamplePNG(t *testing.T, path string, w, h int) {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetRGBA(x, y, color.RGBA{
				R: uint8((x * 255) / max(1, w)),
				G: uint8((y * 255) / max(1, h)),
				B: 180,
				A: 255,
			})
		}
	}
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		t.Fatal(err)
	}
}

func TestImageIOProbeAndDecodePNGJPEGHEIC(t *testing.T) {
	dir := t.TempDir()
	pngPath := filepath.Join(dir, "sample.png")
	jpgPath := filepath.Join(dir, "sample.jpg")
	heicPath := filepath.Join(dir, "sample.heic")

	writeSamplePNG(t, pngPath, 800, 600)

	// Convert to real JPEG and real HEIC using macOS built-in sips
	if out, err := exec.Command("sips", "-s", "format", "jpeg", pngPath, "--out", jpgPath).CombinedOutput(); err != nil {
		t.Fatalf("sips jpeg failed: %v (%s)", err, string(out))
	}
	if out, err := exec.Command("sips", "-s", "format", "heic", pngPath, "--out", heicPath).CombinedOutput(); err != nil {
		t.Fatalf("sips heic failed: %v (%s)", err, string(out))
	}

	for _, tc := range []struct {
		name string
		path string
	}{
		{"PNG", pngPath},
		{"JPEG", jpgPath},
		{"HEIC", heicPath},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w, h, err := ProbeDimensions(tc.path)
			if err != nil {
				t.Fatalf("ProbeDimensions(%s): %v", tc.name, err)
			}
			if w != 800 || h != 600 {
				t.Fatalf("ProbeDimensions(%s) = %dx%d, want 800x600", tc.name, w, h)
			}

			start := time.Now()
			thumb, err := DecodeThumbnail(tc.path, 256)
			elapsed := time.Since(start)
			if err != nil {
				t.Fatalf("DecodeThumbnail(%s): %v", tc.name, err)
			}
			b := thumb.Bounds()
			if b.Dx() != 256 || b.Dy() != 192 {
				t.Fatalf("DecodeThumbnail(%s) size = %dx%d, want 256x192", tc.name, b.Dx(), b.Dy())
			}
			t.Logf("%s probed (800x600) & hardware thumbnail decoded (256x192) in %v", tc.name, elapsed)
		})
	}

	// Verify Apple Silicon hardware ImageIO EncodeImage directly to HEIC & JPEG
	srcImg, err := DecodeThumbnail(pngPath, 400)
	if err != nil {
		t.Fatalf("DecodeThumbnail: %v", err)
	}
	hwHeic := filepath.Join(dir, "hw-encoded.heic")
	tEnc := time.Now()
	if err := EncodeImage(srcImg, hwHeic, ".heic", 85); err != nil {
		t.Fatalf("hardware EncodeImage(.heic) failed: %v", err)
	}
	w, h, err := ProbeDimensions(hwHeic)
	if err != nil || w != 400 || h != 300 {
		t.Fatalf("hardware encoded HEIC probe = %dx%d err=%v, want 400x300", w, h, err)
	}
	t.Logf("Apple Silicon hardware EncodeImage(.heic 400x300) succeeded in %v", time.Since(tEnc))
}

func TestVisionOfflineOCRChineseAndEnglish(t *testing.T) {
	dir := t.TempDir()
	imgPath := filepath.Join(dir, "ocr-test.png")

	// Use macOS swift or python/AppKit? Even simpler: render clean text PNG via swift one-liner or CoreText/sips.
	// Let's use swift (built into macOS CLT) ONLY to generate a crisp test PNG with Chinese + English text,
	// then verify OUR pure-Go (CGO_ENABLED=0) Vision OCR reads it 100% offline!
	swiftCode := `
import AppKit
let size = NSSize(width: 900, height: 260)
let rep = NSBitmapImageRep(bitmapDataPlanes: nil, pixelsWide: 900, pixelsHigh: 260, bitsPerSample: 8, samplesPerPixel: 4, hasAlpha: true, isPlanar: false, colorSpaceName: .deviceRGB, bytesPerRow: 0, bitsPerPixel: 0)!
NSGraphicsContext.saveGraphicsState()
NSGraphicsContext.current = NSGraphicsContext(bitmapImageRep: rep)
NSColor.white.setFill()
NSRect(origin: .zero, size: size).fill()
let attrs: [NSAttributedString.Key: Any] = [
    .font: NSFont.systemFont(ofSize: 56, weight: .bold),
    .foregroundColor: NSColor.black
]
("Picman 极速图片管理 2026" as NSString).draw(at: NSPoint(x: 48, y: 96), withAttributes: attrs)
NSGraphicsContext.restoreGraphicsState()
let data = rep.representation(using: .png, properties: [:])!
try data.write(to: URL(fileURLWithPath: CommandLine.arguments[1]))
`
	if out, err := exec.Command("swift", "-e", swiftCode, imgPath).CombinedOutput(); err != nil {
		t.Skipf("swift test fixture generator unavailable: %v (%s)", err, string(out))
	}

	start := time.Now()
	text, err := RecognizeText(imgPath)
	elapsed := time.Since(start)
	if err != nil {
		t.Fatalf("RecognizeText failed: %v", err)
	}
	t.Logf("Apple Vision offline OCR completed in %v -> %q", elapsed, text)
	if !strings.Contains(text, "Picman") || !strings.Contains(text, "图片管理") {
		t.Fatalf("expected OCR to contain 'Picman' and '图片管理', got %q", text)
	}
}

func TestRecognizeTextForIndexScalesAndSkipsTextless(t *testing.T) {
	dir := t.TempDir()
	withText := filepath.Join(dir, "poster.jpg")
	noText := filepath.Join(dir, "plain.jpg")
	swiftCode := `
import AppKit
func render(_ path: String, _ text: String?) {
    let w = 4000, h = 3000
    let rep = NSBitmapImageRep(bitmapDataPlanes: nil, pixelsWide: w, pixelsHigh: h, bitsPerSample: 8, samplesPerPixel: 4, hasAlpha: true, isPlanar: false, colorSpaceName: .deviceRGB, bytesPerRow: 0, bitsPerPixel: 0)!
    NSGraphicsContext.saveGraphicsState()
    NSGraphicsContext.current = NSGraphicsContext(bitmapImageRep: rep)
    NSGradient(starting: NSColor(calibratedRed: 0.2, green: 0.5, blue: 0.8, alpha: 1), ending: NSColor(calibratedRed: 0.9, green: 0.7, blue: 0.3, alpha: 1))!.draw(in: NSRect(x: 0, y: 0, width: w, height: h), angle: 35)
    if let text = text {
        let attrs: [NSAttributedString.Key: Any] = [.font: NSFont.systemFont(ofSize: 150, weight: .bold), .foregroundColor: NSColor.black]
        (text as NSString).draw(at: NSPoint(x: 200, y: 1300), withAttributes: attrs)
    }
    NSGraphicsContext.restoreGraphicsState()
    try! rep.representation(using: .jpeg, properties: [.compressionFactor: 0.9])!.write(to: URL(fileURLWithPath: path))
}
render(CommandLine.arguments[1], "年终特惠 Summer Sale 50%")
render(CommandLine.arguments[2], nil)
`
	if out, err := exec.Command("swift", "-e", swiftCode, withText, noText).CombinedOutput(); err != nil {
		t.Skipf("swift test fixture generator unavailable: %v (%s)", err, string(out))
	}

	start := time.Now()
	text, err := RecognizeTextForIndex(withText)
	if err != nil {
		t.Fatalf("RecognizeTextForIndex(with text): %v", err)
	}
	t.Logf("4000x3000 with text: %v -> %q", time.Since(start), text)
	if !strings.Contains(text, "年终特惠") || !strings.Contains(text, "Summer Sale") {
		t.Fatalf("expected the poster text, got %q", text)
	}

	start = time.Now()
	text, err = RecognizeTextForIndex(noText)
	if err != nil {
		t.Fatalf("RecognizeTextForIndex(no text): %v", err)
	}
	t.Logf("4000x3000 without text: %v -> %q", time.Since(start), text)
	if text != "" {
		t.Fatalf("expected no text, got %q", text)
	}
	t.Logf("background work paused reason: %q", BackgroundWorkPaused())
}
