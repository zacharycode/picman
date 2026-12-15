//go:build darwin

package darwin

import (
	"fmt"
	"os/exec"
	"runtime"
	"sync"
	"unsafe"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
	"golang.org/x/sys/unix"
)

// SystemMemoryBytes returns total Apple Silicon Unified Memory in bytes.
func SystemMemoryBytes() int64 {
	v, err := unix.SysctlUint64("hw.memsize")
	if err != nil || v == 0 {
		return 16 * 1024 * 1024 * 1024
	}
	return int64(v)
}

var (
	qlMu  sync.Mutex
	qlCmd *exec.Cmd
)

// RevealInFinder opens Finder with path selected.
func RevealInFinder(path string) error {
	return exec.Command("open", "-R", path).Start()
}

// OpenQuickLook previews a file using macOS Quick Look (Space shortcut).
// Replaces any previously open Picman Quick Look process so windows don't pile up.
func OpenQuickLook(path string) error {
	qlMu.Lock()
	defer qlMu.Unlock()
	if qlCmd != nil && qlCmd.Process != nil {
		_ = qlCmd.Process.Kill()
		qlCmd = nil
	}
	cmd := exec.Command("qlmanage", "-p", path)
	if err := cmd.Start(); err != nil {
		return err
	}
	qlCmd = cmd
	go func(c *exec.Cmd) {
		_ = c.Wait()
		qlMu.Lock()
		if qlCmd == c {
			qlCmd = nil
		}
		qlMu.Unlock()
	}(cmd)
	return nil
}

var pbState struct {
	once                 sync.Once
	err                  error
	poolPush             func() uintptr
	poolPop              func(uintptr)
	clsNSPasteboard      objc.Class
	clsNSImage           objc.Class
	clsNSURL             objc.Class
	clsNSArray           objc.Class
	clsNSBitmapImageRep  objc.Class
	selGeneralPasteboard objc.SEL
	selClearContents     objc.SEL
	selWriteObjects      objc.SEL
	selAlloc             objc.SEL
	selRelease           objc.SEL
	selInitWithContents  objc.SEL
	selFileURLWithPath   objc.SEL
	selArrayWithObject   objc.SEL
	selDataForType       objc.SEL
	selImageRepWithData  objc.SEL
	selRepUsingTypeProps objc.SEL
	selBytes             objc.SEL
	selLength            objc.SEL
	clsNSDictionary      objc.Class
	selDictionary        objc.SEL
}

func loadPasteboard() error {
	pbState.once.Do(func() {
		if err := loadVision(); err != nil {
			// Ensure Foundation + NSString helpers are loaded
			pbState.err = err
			return
		}
		if _, err := purego.Dlopen("/System/Library/Frameworks/AppKit.framework/AppKit", purego.RTLD_NOW|purego.RTLD_GLOBAL); err != nil {
			pbState.err = err
			return
		}
		pbState.poolPush = visionState.poolPush
		pbState.poolPop = visionState.poolPop
		pbState.clsNSPasteboard = objc.GetClass("NSPasteboard")
		pbState.clsNSImage = objc.GetClass("NSImage")
		pbState.clsNSURL = objc.GetClass("NSURL")
		pbState.clsNSArray = objc.GetClass("NSArray")
		pbState.clsNSBitmapImageRep = objc.GetClass("NSBitmapImageRep")
		pbState.clsNSDictionary = objc.GetClass("NSDictionary")

		pbState.selGeneralPasteboard = objc.RegisterName("generalPasteboard")
		pbState.selClearContents = objc.RegisterName("clearContents")
		pbState.selWriteObjects = objc.RegisterName("writeObjects:")
		pbState.selAlloc = objc.RegisterName("alloc")
		pbState.selRelease = objc.RegisterName("release")
		pbState.selInitWithContents = objc.RegisterName("initWithContentsOfFile:")
		pbState.selFileURLWithPath = objc.RegisterName("fileURLWithPath:")
		pbState.selArrayWithObject = objc.RegisterName("arrayWithObject:")
		pbState.selDataForType = objc.RegisterName("dataForType:")
		pbState.selImageRepWithData = objc.RegisterName("imageRepWithData:")
		pbState.selRepUsingTypeProps = objc.RegisterName("representationUsingType:properties:")
		pbState.selBytes = objc.RegisterName("bytes")
		pbState.selLength = objc.RegisterName("length")
		pbState.selDictionary = objc.RegisterName("dictionary")
	})
	return pbState.err
}

// CopyImageToClipboard copies the image at path onto macOS NSPasteboard
// so it can be pasted directly into Figma, Slack, Keynote, WeChat, or Finder.
func CopyImageToClipboard(path string) error {
	if err := loadPasteboard(); err != nil {
		return err
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	pool := pbState.poolPush()
	defer pbState.poolPop(pool)

	pb := objc.Send[objc.ID](objc.ID(pbState.clsNSPasteboard), pbState.selGeneralPasteboard)
	if pb == 0 {
		return fmt.Errorf("generalPasteboard unavailable")
	}
	nsPath := makeNSString(path)
	imgAlloc := objc.Send[objc.ID](objc.ID(pbState.clsNSImage), pbState.selAlloc)
	nsImg := objc.Send[objc.ID](imgAlloc, pbState.selInitWithContents, nsPath)
	if nsImg != 0 {
		defer objc.Send[uintptr](nsImg, pbState.selRelease)
		objc.Send[int64](pb, pbState.selClearContents)
		arr := objc.Send[objc.ID](objc.ID(pbState.clsNSArray), pbState.selArrayWithObject, nsImg)
		if objc.Send[bool](pb, pbState.selWriteObjects, arr) {
			return nil
		}
	}
	// Fallback: copy file URL if NSImage couldn't directly parse (e.g. PDF/SVG)
	url := objc.Send[objc.ID](objc.ID(pbState.clsNSURL), pbState.selFileURLWithPath, nsPath)
	if url == 0 {
		return fmt.Errorf("failed to copy %s to clipboard", path)
	}
	objc.Send[int64](pb, pbState.selClearContents)
	arr := objc.Send[objc.ID](objc.ID(pbState.clsNSArray), pbState.selArrayWithObject, url)
	if !objc.Send[bool](pb, pbState.selWriteObjects, arr) {
		return fmt.Errorf("NSPasteboard writeObjects failed")
	}
	return nil
}

// ReadClipboardImage reads PNG/TIFF image bytes from macOS NSPasteboard (for Cmd+V collection).
func ReadClipboardImage() ([]byte, string, bool) {
	if err := loadPasteboard(); err != nil {
		return nil, "", false
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	pool := pbState.poolPush()
	defer pbState.poolPop(pool)

	pb := objc.Send[objc.ID](objc.ID(pbState.clsNSPasteboard), pbState.selGeneralPasteboard)
	if pb == 0 {
		return nil, "", false
	}

	// Prefer PNG directly
	if data := objc.Send[objc.ID](pb, pbState.selDataForType, makeNSString("public.png")); data != 0 {
		if b := nsDataToBytes(data); len(b) > 0 {
			return b, "clipboard.png", true
		}
	}
	// Fallback: TIFF -> PNG via NSBitmapImageRep
	if tiff := objc.Send[objc.ID](pb, pbState.selDataForType, makeNSString("public.tiff")); tiff != 0 {
		rep := objc.Send[objc.ID](objc.ID(pbState.clsNSBitmapImageRep), pbState.selImageRepWithData, tiff)
		if rep != 0 {
			empty := objc.Send[objc.ID](objc.ID(pbState.clsNSDictionary), pbState.selDictionary)
			// NSBitmapImageFileTypePNG = 4
			pngData := objc.Send[objc.ID](rep, pbState.selRepUsingTypeProps, uint64(4), empty)
			if b := nsDataToBytes(pngData); len(b) > 0 {
				return b, "clipboard.png", true
			}
		}
	}
	return nil, "", false
}

func nsDataToBytes(data objc.ID) []byte {
	if data == 0 {
		return nil
	}
	n := objc.Send[uint64](data, pbState.selLength)
	if n == 0 || n > 128*1024*1024 {
		return nil
	}
	ptr := objc.Send[unsafe.Pointer](data, pbState.selBytes)
	if ptr == nil {
		return nil
	}
	out := make([]byte, n)
	copy(out, unsafe.Slice((*byte)(ptr), n))
	return out
}
