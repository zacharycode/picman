//go:build darwin

package darwin

import (
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sync"
	"time"
	"unsafe"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
)

// File promises: remote-desktop apps (and some cloud and chat apps) copy
// files that exist only on the other machine. The clipboard holds a
// promise; the file is written when the app pasting it names a folder and
// asks for it, which Finder does. Two kinds are in use:
//
//   - the Pasteboard Manager's promised-file-url flavor: the receiver sets
//     a paste location, then reading the flavor makes the sender write the
//     file there and answer with its URL;
//   - NSFilePromiseProvider (com.apple.NSFilePromiseItemMetaData), read with
//     NSFilePromiseReceiver.

const (
	typePromisedFileURL = "com.apple.pasteboard.promised-file-url"
	typeFilePromiseMeta = "com.apple.NSFilePromiseItemMetaData"
	clipboardName       = "com.apple.pasteboard.clipboard"
)

var carbon struct {
	once sync.Once
	err  error

	create          func(name uintptr, out *uintptr) int32
	synchronize     func(pb uintptr) uint32
	setPasteLoc     func(pb uintptr, url uintptr) int32
	itemCount       func(pb uintptr, out *uint) int32
	itemID          func(pb uintptr, index int, out *uintptr) int32
	copyFlavors     func(pb uintptr, item uintptr, out *uintptr) int32
	copyFlavorData  func(pb uintptr, item uintptr, flavor uintptr, out *uintptr) int32
	cfRelease       func(uintptr)
	cfArrayCount    func(uintptr) int
	cfArrayValue    func(uintptr, int) uintptr
	cfDataLength    func(uintptr) int
	cfDataBytePtr   func(uintptr) unsafe.Pointer
	clear           func(pb uintptr) int32
	putItemFlavor   func(pb uintptr, item uintptr, flavor uintptr, data uintptr, flags uint32) int32
	setPromiseKeep  func(pb uintptr, keeper uintptr, ctx uintptr) int32
	copyPasteLoc    func(pb uintptr, out *uintptr) int32
	cfDataCreate    func(alloc uintptr, bytes unsafe.Pointer, n int) uintptr
	copyName        func(pb uintptr, out *uintptr) int32
	resolvePromises func(pb uintptr) int32
}

func loadCarbonPasteboard() error {
	carbon.once.Do(func() {
		if err := loadPasteboard(); err != nil {
			carbon.err = err
			return
		}
		hi, err := purego.Dlopen("/System/Library/Frameworks/ApplicationServices.framework/ApplicationServices", purego.RTLD_NOW|purego.RTLD_GLOBAL)
		if err != nil {
			carbon.err = err
			return
		}
		cf, err := purego.Dlopen("/System/Library/Frameworks/CoreFoundation.framework/CoreFoundation", purego.RTLD_NOW|purego.RTLD_GLOBAL)
		if err != nil {
			carbon.err = err
			return
		}
		purego.RegisterLibFunc(&carbon.create, hi, "PasteboardCreate")
		purego.RegisterLibFunc(&carbon.synchronize, hi, "PasteboardSynchronize")
		purego.RegisterLibFunc(&carbon.setPasteLoc, hi, "PasteboardSetPasteLocation")
		purego.RegisterLibFunc(&carbon.itemCount, hi, "PasteboardGetItemCount")
		purego.RegisterLibFunc(&carbon.itemID, hi, "PasteboardGetItemIdentifier")
		purego.RegisterLibFunc(&carbon.copyFlavors, hi, "PasteboardCopyItemFlavors")
		purego.RegisterLibFunc(&carbon.copyFlavorData, hi, "PasteboardCopyItemFlavorData")
		purego.RegisterLibFunc(&carbon.clear, hi, "PasteboardClear")
		purego.RegisterLibFunc(&carbon.putItemFlavor, hi, "PasteboardPutItemFlavor")
		purego.RegisterLibFunc(&carbon.setPromiseKeep, hi, "PasteboardSetPromiseKeeper")
		purego.RegisterLibFunc(&carbon.copyPasteLoc, hi, "PasteboardCopyPasteLocation")
		purego.RegisterLibFunc(&carbon.copyName, hi, "PasteboardCopyName")
		purego.RegisterLibFunc(&carbon.resolvePromises, hi, "PasteboardResolvePromises")
		purego.RegisterLibFunc(&carbon.cfRelease, cf, "CFRelease")
		purego.RegisterLibFunc(&carbon.cfArrayCount, cf, "CFArrayGetCount")
		purego.RegisterLibFunc(&carbon.cfArrayValue, cf, "CFArrayGetValueAtIndex")
		purego.RegisterLibFunc(&carbon.cfDataLength, cf, "CFDataGetLength")
		purego.RegisterLibFunc(&carbon.cfDataBytePtr, cf, "CFDataGetBytePtr")
		purego.RegisterLibFunc(&carbon.cfDataCreate, cf, "CFDataCreate")
	})
	return carbon.err
}

// ClipboardHasPromises reports whether the clipboard holds promised files.
func ClipboardHasPromises() bool {
	types := ClipboardTypes()
	return slices.Contains(types, typePromisedFileURL) || slices.Contains(types, typeFilePromiseMeta)
}

// ReceiveClipboardPromises asks the app that copied promised files to
// write them into dest, and returns their paths. The sender may fetch them
// over the network, so it blocks, for timeout at most: call it off the main
// thread.
func ReceiveClipboardPromises(dest string, timeout time.Duration) ([]string, error) {
	return receivePromises(clipboardName, dest, timeout)
}

func receivePromises(board, dest string, timeout time.Duration) ([]string, error) {
	if err := loadCarbonPasteboard(); err != nil {
		return nil, err
	}
	type result struct {
		paths []string
		err   error
	}
	done := make(chan result, 1)
	go func() {
		paths, err := carbonReceive(board, dest)
		if err == nil && len(paths) == 0 && board == clipboardName {
			paths, err = receiverReceive(dest, timeout)
		}
		done <- result{paths, err}
	}()
	select {
	case r := <-done:
		return r.paths, r.err
	case <-time.After(timeout):
		return nil, errors.New("等待远程文件超时")
	}
}

// carbonReceive resolves the promised-file-url flavors of board into dest.
func carbonReceive(board, dest string) ([]string, error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	pool := pbState.poolPush()
	defer pbState.poolPop(pool)

	var pb uintptr
	if st := carbon.create(uintptr(makeNSString(board)), &pb); st != 0 || pb == 0 {
		return nil, errors.New("打不开剪贴板")
	}
	defer carbon.cfRelease(pb)
	carbon.synchronize(pb)
	loc := objc.ID(pbState.clsNSURL).Send(objc.RegisterName("fileURLWithPath:isDirectory:"), makeNSString(dest), true)
	if st := carbon.setPasteLoc(pb, uintptr(loc)); st != 0 {
		return nil, errors.New("无法设置粘贴位置")
	}
	var n uint
	carbon.itemCount(pb, &n)
	debugf("promise: board %s items %d", board, n)
	var out []string
	flavor := uintptr(makeNSString(typePromisedFileURL))
	for i := 1; i <= int(n); i++ {
		var item uintptr
		if carbon.itemID(pb, i, &item) != 0 {
			continue
		}
		if !carbonHasFlavor(pb, item, typePromisedFileURL) {
			debugf("promise: item %d has no promised url", i)
			continue
		}
		var data uintptr
		if st := carbon.copyFlavorData(pb, item, flavor, &data); st != 0 || data == 0 {
			debugf("promise: item %d copy status %d", i, st)
			continue
		}
		raw := string(unsafe.Slice((*byte)(carbon.cfDataBytePtr(data)), carbon.cfDataLength(data)))
		carbon.cfRelease(data)
		if p := fileURLPath(raw); p != "" {
			out = append(out, p)
		}
	}
	return existing(out), nil
}

func carbonHasFlavor(pb, item uintptr, want string) bool {
	var flavors uintptr
	if carbon.copyFlavors(pb, item, &flavors) != 0 || flavors == 0 {
		return false
	}
	defer carbon.cfRelease(flavors)
	for j := range carbon.cfArrayCount(flavors) {
		name := goStringFromNSString(objc.ID(carbon.cfArrayValue(flavors, j)))
		debugf("promise: flavor %q", name)
		if name == want {
			return true
		}
	}
	return false
}

// receiverReceive reads NSFilePromiseProvider promises off the clipboard.
func receiverReceive(dest string, timeout time.Duration) ([]string, error) {
	cls := objc.GetClass("NSFilePromiseReceiver")
	if cls == 0 {
		return nil, nil
	}
	pool := pbState.poolPush()
	pb := objc.Send[objc.ID](objc.ID(pbState.clsNSPasteboard), pbState.selGeneralPasteboard)
	classes := objc.ID(pbState.clsNSArray).Send(pbState.selArrayWithObject, objc.ID(cls))
	receivers := pb.Send(objc.RegisterName("readObjectsForClasses:options:"), classes, objc.ID(0))
	n := 0
	if receivers != 0 {
		n = int(objc.Send[uint64](receivers, objc.RegisterName("count")))
	}
	if n == 0 {
		pbState.poolPop(pool)
		return nil, nil
	}
	type got struct {
		path string
		err  error
	}
	ch := make(chan got, 64)
	want := 0
	queue := objc.ID(objc.GetClass("NSOperationQueue")).Send(pbState.selAlloc).Send(objc.RegisterName("init"))
	block := objc.NewBlock(func(_ objc.Block, u objc.ID, e objc.ID) {
		if e != 0 {
			ch <- got{err: errors.New(goStringFromNSString(e.Send(objc.RegisterName("localizedDescription"))))}
			return
		}
		ch <- got{path: goStringFromNSString(u.Send(objc.RegisterName("path")))}
	})
	loc := objc.ID(pbState.clsNSURL).Send(objc.RegisterName("fileURLWithPath:isDirectory:"), makeNSString(dest), true)
	empty := objc.Send[objc.ID](objc.ID(pbState.clsNSDictionary), pbState.selDictionary)
	for i := range n {
		r := receivers.Send(objc.RegisterName("objectAtIndex:"), uint64(i))
		names := r.Send(objc.RegisterName("fileNames"))
		want += max(1, int(objc.Send[uint64](names, objc.RegisterName("count"))))
		r.Send(objc.RegisterName("receivePromisedFilesAtDestination:options:operationQueue:reader:"), loc, empty, queue, block)
	}
	pbState.poolPop(pool)

	var out []string
	var firstErr error
	deadline := time.After(timeout)
	for range want {
		select {
		case g := <-ch:
			if g.err != nil && firstErr == nil {
				firstErr = g.err
			}
			if g.path != "" {
				out = append(out, g.path)
			}
		case <-deadline:
			return existing(out), errors.New("等待远程文件超时")
		}
	}
	if len(out) == 0 {
		return nil, firstErr
	}
	return existing(out), nil
}

var debugf = func(string, ...any) {}

func fileURLPath(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "file" {
		if filepath.IsAbs(raw) {
			return raw
		}
		return ""
	}
	return u.Path
}

func existing(paths []string) []string {
	var out []string
	for _, p := range paths {
		if _, err := os.Stat(p); err == nil {
			out = append(out, p)
		}
	}
	return out
}
