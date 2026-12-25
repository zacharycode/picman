//go:build darwin

package darwin

import (
	"runtime"

	"github.com/ebitengine/purego/objc"
)

// ReadClipboardFiles returns the local files on the general pasteboard, the
// way Finder's Copy puts them there: one item per file, each with a
// public.file-url that may be a file reference URL (file:///.file/id=…).
func ReadClipboardFiles() []string {
	if err := loadPasteboard(); err != nil {
		return nil
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	pool := pbState.poolPush()
	defer pbState.poolPop(pool)

	return pasteboardFiles(objc.Send[objc.ID](objc.ID(pbState.clsNSPasteboard), pbState.selGeneralPasteboard))
}

func pasteboardFiles(pb objc.ID) []string {
	if pb == 0 {
		return nil
	}
	items := objc.Send[objc.ID](pb, objc.RegisterName("pasteboardItems"))
	if items == 0 {
		return nil
	}
	var out []string
	n := objc.Send[uint64](items, objc.RegisterName("count"))
	for i := range n {
		item := objc.Send[objc.ID](items, objc.RegisterName("objectAtIndex:"), i)
		raw := objc.Send[objc.ID](item, objc.RegisterName("stringForType:"), makeNSString("public.file-url"))
		if raw == 0 {
			continue
		}
		u := objc.Send[objc.ID](objc.ID(pbState.clsNSURL), objc.RegisterName("URLWithString:"), raw)
		if u == 0 {
			continue
		}
		// filePathURL resolves file reference URLs to path URLs.
		if p := objc.Send[objc.ID](u, objc.RegisterName("filePathURL")); p != 0 {
			u = p
		}
		if path := goStringFromNSString(objc.Send[objc.ID](u, objc.RegisterName("path"))); path != "" {
			out = append(out, path)
		}
	}
	return out
}

// ClipboardTypes lists the types of the general pasteboard's items, for the
// run log when a paste finds nothing it can use.
func ClipboardTypes() []string {
	if err := loadPasteboard(); err != nil {
		return nil
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	pool := pbState.poolPush()
	defer pbState.poolPop(pool)

	return pasteboardTypes(objc.Send[objc.ID](objc.ID(pbState.clsNSPasteboard), pbState.selGeneralPasteboard))
}

func pasteboardTypes(pb objc.ID) []string {
	if pb == 0 {
		return nil
	}
	types := objc.Send[objc.ID](pb, objc.RegisterName("types"))
	if types == 0 {
		return nil
	}
	var out []string
	n := objc.Send[uint64](types, objc.RegisterName("count"))
	for i := range n {
		out = append(out, goStringFromNSString(objc.Send[objc.ID](types, objc.RegisterName("objectAtIndex:"), i)))
	}
	return out
}
