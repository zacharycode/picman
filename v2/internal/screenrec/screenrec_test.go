package screenrec

import (
	"context"
	"encoding/binary"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// recorder returns the native recorder, or skips where it is not built
// (`mygo native check ./internal/screenrec` builds it).
func recorder(t *testing.T) Recorder {
	t.Helper()
	if runtime.GOOS != "darwin" {
		t.Skip("macOS only")
	}
	r, err := NewRecorder()
	if err != nil {
		t.Skipf("native recorder unavailable: %v", err)
	}
	return r
}

func ctx(t *testing.T) context.Context {
	c, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	t.Cleanup(cancel)
	return c
}

func TestSyntheticRecordingSaves(t *testing.T) {
	r := recorder(t)
	dir := t.TempDir()
	for _, codec := range []Codec{HEVC, H264} {
		path, err := r.WriteSynthetic(ctx(t), Synthetic{Dir: dir, BaseName: "rec-" + string(codec), Width: 640, Height: 360, FPS: 30, Frames: 90, Codec: codec, BitsPerPixel: 0.05})
		if err != nil {
			t.Fatalf("%s: %v", codec, err)
		}
		if filepath.Base(path) != "rec-"+string(codec)+".mp4" {
			t.Fatalf("saved as %s", path)
		}
		p, err := r.Probe(ctx(t), path)
		if err != nil {
			t.Fatal(err)
		}
		if p.VideoTracks != 1 || p.Width != 640 || p.Height != 360 || p.Duration < 2.9 || p.Duration > 3.1 {
			t.Fatalf("%s: probe %+v", codec, p)
		}
		info, _ := os.Stat(path)
		t.Logf("%s: 3 s of 640×360 → %d KB", codec, info.Size()/1024)
	}
	if left, _ := FindUnfinished(dir); len(left) != 0 {
		t.Fatalf("in-progress files left behind: %v", left)
	}
}

// The helper process writes a recording and exits without finishing it, as
// a crash would.
func TestHelperAbandon(t *testing.T) {
	dir := os.Getenv("PICMAN_SCREENREC_ABANDON")
	if dir == "" {
		t.Skip("helper process")
	}
	r, err := NewRecorder()
	if err != nil {
		t.Fatal(err)
	}
	path, err := r.WriteSynthetic(context.Background(), Synthetic{Dir: dir, BaseName: "crash", Width: 640, Height: 360, FPS: 30, Frames: 300, Codec: HEVC, BitsPerPixel: 0.05, Abandon: true})
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout.WriteString("ABANDONED " + path + "\n")
	os.Exit(0) // no deferred cleanup, no finishWriting: a crash.
}

func abandonRecording(t *testing.T, dir string) string {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^TestHelperAbandon$", "-test.count=1")
	cmd.Env = append(os.Environ(), "PICMAN_SCREENREC_ABANDON="+dir)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("helper: %v\n%s", err, out)
	}
	left, _ := FindUnfinished(dir)
	if len(left) != 1 || !strings.Contains(string(out), "ABANDONED "+left[0]) {
		t.Fatalf("unfinished files %v; helper said:\n%s", left, out)
	}
	return left[0]
}

func TestCrashedRecordingRecovers(t *testing.T) {
	r := recorder(t)
	dir := t.TempDir()
	path := abandonRecording(t, dir)

	dst, p, err := Recover(ctx(t), r, path)
	if err != nil {
		t.Fatalf("recover: %v", err)
	}
	if filepath.Base(dst) != "crash"+RecoveredMarker+".mp4" {
		t.Fatalf("recovered as %s", dst)
	}
	// 10 s were written; fragments every 2 s, so at least 6 s survive.
	if p.VideoTracks != 1 || p.Duration < 6 {
		t.Fatalf("recovered %+v", p)
	}
	t.Logf("recovered %.2f s of 10 s", p.Duration)
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("unfinished file still there: %v", err)
	}
}

// A power cut can leave half a fragment at the end of the file.
func TestTornTailRecovers(t *testing.T) {
	r := recorder(t)
	dir := t.TempDir()
	path := abandonRecording(t, dir)
	good, _ := os.Stat(path)

	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	var hdr [8]byte
	binary.BigEndian.PutUint32(hdr[:4], 1<<20) // claims 1 MB, holds 4 KB
	copy(hdr[4:], "moof")
	f.Write(hdr[:])
	f.Write(make([]byte, 4096))
	f.Close()

	kept, err := TrimIncomplete(path)
	if err != nil {
		t.Fatal(err)
	}
	if kept > good.Size() {
		t.Fatalf("kept %d bytes of a %d byte file with a torn tail", kept, good.Size())
	}
	_, p, err := Recover(ctx(t), r, path)
	if err != nil || p.Duration < 6 {
		t.Fatalf("recover after torn tail: %+v %v", p, err)
	}
}

func TestUnrecoverableFileIsKept(t *testing.T) {
	r := recorder(t)
	dir := t.TempDir()
	path := filepath.Join(dir, "x"+InProgressMarker+".mp4")
	os.WriteFile(path, []byte("not a movie at all"), 0o644)
	kept, _, err := Recover(ctx(t), r, path)
	if err == nil {
		t.Fatal("a file without a movie recovered")
	}
	if filepath.Base(kept) != "x"+BrokenMarker+".mp4" {
		t.Fatalf("kept as %q", kept)
	}
	if _, err := os.Stat(kept); err != nil {
		t.Fatal(err)
	}
}

func TestTrimKeepsWholeBoxes(t *testing.T) {
	box := func(typ string, n int) []byte {
		b := make([]byte, n)
		binary.BigEndian.PutUint32(b, uint32(n))
		copy(b[4:], typ)
		return b
	}
	join := func(bs ...[]byte) []byte {
		var out []byte
		for _, b := range bs {
			out = append(out, b...)
		}
		return out
	}
	open := func(n int) []byte { b := box("mdat", n); binary.BigEndian.PutUint32(b, 0); return b }
	path := filepath.Join(t.TempDir(), "a.mp4")
	for _, c := range []struct {
		name string
		data []byte
		keep int64
	}{
		// AVAssetWriter: data, then its header; the fragment in progress
		// is an mdat of size 0.
		{"apple layout, in progress", join(box("ftyp", 28), box("mdat", 50), box("moov", 100), box("mdat", 200), box("moof", 40), box("wide", 8), open(300)), 28 + 50 + 100 + 200 + 40 + 8},
		{"apple layout, torn data", join(box("ftyp", 28), box("mdat", 50), box("moov", 100), box("mdat", 200), box("moof", 40), box("mdat", 300)[:120]), 28 + 50 + 100 + 200 + 40},
		{"apple layout, data without header", join(box("ftyp", 28), box("mdat", 50), box("moov", 100), box("mdat", 200), box("moof", 40), box("mdat", 60)), 28 + 50 + 100 + 200 + 40},
		// Header first: a header whose data was torn goes too.
		{"header first, torn", join(box("ftyp", 24), box("moov", 100), box("moof", 40), box("mdat", 200), box("moof", 40), box("mdat", 300)[:120]), 24 + 100 + 40 + 200},
		{"garbage after an open box", join(box("ftyp", 28), box("moov", 100), open(64), box("moof", 1<<20)[:64]), 28 + 100},
	} {
		os.WriteFile(path, c.data, 0o644)
		kept, err := TrimIncomplete(path)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if info, _ := os.Stat(path); kept != c.keep || info.Size() != c.keep {
			t.Fatalf("%s: kept %d (file %d), want %d", c.name, kept, info.Size(), c.keep)
		}
	}
	os.WriteFile(path, box("mdat", 64), 0o644)
	if _, err := TrimIncomplete(path); !errors.Is(err, ErrUnreadable) {
		t.Fatalf("file without moov: %v", err)
	}
}

func TestEstimates(t *testing.T) {
	w, h := OutputSize(3024, 1964, 0, HEVC)
	if w != 3024 || h != 1964 {
		t.Fatalf("native size %d×%d", w, h)
	}
	if w, h = OutputSize(3024, 1964, 1920, HEVC); w != 1920 || h != 1246 {
		t.Fatalf("1080p cap %d×%d", w, h)
	}
	if w, h = OutputSize(6016, 3384, 0, H264); w != 4096 {
		t.Fatalf("H.264 cap %d×%d", w, h)
	}
	std := BytesPerMinute(1920, 1080, 30, BitsPerPixel(QualityStandard, HEVC), false, false)
	if mb := std >> 20; mb < 15 || mb > 30 {
		t.Fatalf("1080p30 standard HEVC: %d MB/min", mb)
	}
	if BitsPerPixel(QualityStandard, H264) <= BitsPerPixel(QualityStandard, HEVC) {
		t.Fatal("H.264 should need more bits than HEVC")
	}
	if Bitrate(1920, 1080, 60, 0.05) <= Bitrate(1920, 1080, 30, 0.05) {
		t.Fatal("60 fps should get more bits than 30")
	}
}
