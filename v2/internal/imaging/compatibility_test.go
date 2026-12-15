package imaging

import (
	"image"
	"image/png"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"picman/internal/darwin"
	"strings"
	"testing"
)

func TestCompatibilityImageIntegrity(t *testing.T) {
	d := t.TempDir()
	p := filepath.Join(d, "wide.png")
	f, err := os.Create(p)
	if err != nil {
		t.Fatal(err)
	}
	if err = png.Encode(f, image.NewRGBA(image.Rect(0, 0, 6000, 1000))); err != nil {
		t.Fatal(err)
	}
	f.Close()
	w, h, err := RotateFile(p, 1)
	if err != nil {
		t.Fatal(err)
	}
	w2, h2, err := darwin.ProbeDimensions(p)
	t.Logf("input 6000x1000 -> rotate (%dx%d) -> on-disk %dx%d, err %v", w, h, w2, h2, err)
	if w2 != 1000 || h2 != 6000 {
		t.Errorf("rotation changed the image resolution")
	}
}
func TestCompatibilityWEBP(t *testing.T) {
	imgdir, err := exec.Command("go", "list", "-m", "-f", "{{.Dir}}", "golang.org/x/image").Output()
	if err != nil {
		t.Fatal(err)
	}
	source := filepath.Join(strings.TrimSpace(string(imgdir)), "testdata/blue-purple-pink.lossless.webp")
	data, err := os.ReadFile(source)
	if err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(t.TempDir(), "example.webp")
	if err = os.WriteFile(p, data, 0644); err != nil {
		t.Fatal(err)
	}
	w, h, err := RotateFile(p, 1)
	if err != nil {
		t.Fatal(err)
	}
	out, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("rotate %dx%d, before %s, after %s", w, h, http.DetectContentType(data), http.DetectContentType(out))
	if http.DetectContentType(out) != "image/webp" {
		t.Errorf("unexpected format on disk")
	}
}
func TestCompatibilitySVG(t *testing.T) {
	files, err := filepath.Glob("../../../public/mock/*.svg")
	if err != nil || len(files) == 0 {
		t.Fatalf("Missing SVG fixtures: %v", err)
	}
	for _, f := range files {
		f, err = filepath.Abs(f)
		if err != nil {
			t.Fatal(err)
		}
		b, err := darwin.DecodeThumbnail(f, 256)
		if err != nil {
			t.Errorf("%v", err)
		} else {
			t.Logf("SVG ok: %v", b.Bounds())
		}
	}
}
