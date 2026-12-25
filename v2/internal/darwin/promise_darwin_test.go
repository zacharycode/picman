//go:build darwin

package darwin

import (
	"image"
	"image/color"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
	"unsafe"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
)

// The promise sender runs in its own process, as a remote-desktop app
// would: the test binary run again with PICMAN_PROMISE_SENDER set to the
// name of a private pasteboard, serving it from the main thread's run loop.
func init() {
	if os.Getenv("PICMAN_PROMISE_SENDER") != "" {
		runtime.LockOSThread()
	}
}

func TestMain(m *testing.M) {
	if board := os.Getenv("PICMAN_PROMISE_SENDER"); board != "" {
		os.Exit(servePromise(board, os.Getenv("PICMAN_PROMISE_NAME")))
	}
	os.Exit(m.Run())
}

// servePromise promises one PNG named name on board, writes it where the
// receiver asks, then serves until it is asked or 20 s pass.
func servePromise(board, name string) int {
	if err := loadCarbonPasteboard(); err != nil {
		return 2
	}
	cf, _ := purego.Dlopen("/System/Library/Frameworks/CoreFoundation.framework/CoreFoundation", purego.RTLD_NOW|purego.RTLD_GLOBAL)
	var runInMode func(mode uintptr, seconds float64, returnAfter bool) int32
	purego.RegisterLibFunc(&runInMode, cf, "CFRunLoopRunInMode")
	mode := uintptr(makeNSString("kCFRunLoopDefaultMode"))

	var pb uintptr
	if carbon.create(uintptr(makeNSString(board)), &pb) != 0 {
		return 3
	}
	carbon.clear(pb)
	served := false
	keeper := purego.NewCallback(func(pb, item, flavor, ctx uintptr) uintptr {
		var loc uintptr
		if carbon.copyPasteLoc(pb, &loc) != 0 || loc == 0 {
			return 1
		}
		dir := goStringFromNSString(objc.ID(loc).Send(objc.RegisterName("path")))
		p := filepath.Join(dir, name)
		f, err := os.Create(p)
		if err != nil {
			return 1
		}
		img := image.NewRGBA(image.Rect(0, 0, 4, 3))
		img.Set(1, 1, color.RGBA{255, 0, 0, 255})
		png.Encode(f, img)
		f.Close()
		u := goStringFromNSString(objc.ID(pbState.clsNSURL).Send(pbState.selFileURLWithPath, makeNSString(p)).Send(objc.RegisterName("absoluteString")))
		b := []byte(u)
		data := carbon.cfDataCreate(0, unsafe.Pointer(&b[0]), len(b))
		carbon.putItemFlavor(pb, item, flavor, data, 0)
		served = true
		return 0
	})
	carbon.setPromiseKeep(pb, keeper, 0)
	// No data (kPasteboardPromisedData) is what makes the flavor a promise.
	if carbon.putItemFlavor(pb, 1, uintptr(makeNSString(typePromisedFileURL)), 0, 0) != 0 {
		return 4
	}
	ct := []byte("public.png")
	carbon.putItemFlavor(pb, 1, uintptr(makeNSString("com.apple.pasteboard.promised-file-content-type")),
		carbon.cfDataCreate(0, unsafe.Pointer(&ct[0]), len(ct)), 0)
	os.Stdout.WriteString("ready\n")
	for start := time.Now(); !served && time.Since(start) < 20*time.Second; {
		runInMode(mode, 0.1, false)
	}
	// Linger a moment so the receiver reads the answer.
	for start := time.Now(); time.Since(start) < 500*time.Millisecond; {
		runInMode(mode, 0.05, false)
	}
	return 0
}

// TestReceivePromisedFile: a file another app promised (as remote-desktop
// apps do) is written into the paste location and its path returned.
func TestReceivePromisedFile(t *testing.T) {
	if err := loadCarbonPasteboard(); err != nil {
		t.Skip(err)
	}
	board := "app.picman.test.promise." + strings.ReplaceAll(t.Name(), "/", "-") + "." + time.Now().Format("150405.000")
	cmd := exec.Command(os.Args[0], "-test.run=^$")
	cmd.Stderr = os.Stderr
	cmd.Env = append(os.Environ(), "PICMAN_PROMISE_SENDER="+board, "PICMAN_PROMISE_NAME=remote shot.png")
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer cmd.Wait()
	buf := make([]byte, 6)
	if _, err := out.Read(buf); err != nil || string(buf) != "ready\n" {
		cmd.Process.Kill()
		t.Fatalf("sender not ready: %q %v", buf, err)
	}
	debugf = t.Logf
	defer func() { debugf = func(string, ...any) {} }()
	dest := t.TempDir()
	paths, err := receivePromises(board, dest, 15*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if len(paths) != 1 || filepath.Base(paths[0]) != "remote shot.png" {
		t.Fatalf("received %q", paths)
	}
	real, _ := filepath.EvalSymlinks(dest)
	got, _ := filepath.EvalSymlinks(filepath.Dir(paths[0]))
	if got != real {
		t.Fatalf("written to %q, want %q", got, real)
	}
	f, err := os.Open(paths[0])
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, _, err := image.Decode(f); err != nil {
		t.Fatalf("not an image: %v", err)
	}
}
