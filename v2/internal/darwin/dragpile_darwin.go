//go:build darwin

package darwin

import (
	"sync"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
)

// nsDraggingFormationPile gathers the items of a drag into a pile under
// the pointer, as Finder does, with the count of them on it.
const nsDraggingFormationPile = 2

var pileOnce sync.Once

// PileDraggedItems makes the drags the window starts gather their items
// into a pile under the pointer, animated by the system, instead of each
// item keeping its own frame. MyGo's drag source asks no formation, so its
// first callback of a drag sets one before handing over. Call it on the
// main thread, once a drag source exists or is about to; later calls do
// nothing.
func PileDraggedItems() {
	pileOnce.Do(func() {
		lib, err := purego.Dlopen("/usr/lib/libobjc.A.dylib", purego.RTLD_NOW|purego.RTLD_GLOBAL)
		if err != nil {
			return
		}
		var getMethod func(cls objc.Class, sel objc.SEL) uintptr
		var getImp func(m uintptr) uintptr
		var setImp func(m uintptr, imp uintptr) uintptr
		purego.RegisterLibFunc(&getMethod, lib, "class_getInstanceMethod")
		purego.RegisterLibFunc(&getImp, lib, "method_getImplementation")
		purego.RegisterLibFunc(&setImp, lib, "method_setImplementation")

		cls := objc.GetClass("MyGoDragSource")
		if cls == 0 {
			return
		}
		sel := objc.RegisterName("draggingSession:sourceOperationMaskForDraggingContext:")
		m := getMethod(cls, sel)
		if m == 0 {
			return
		}
		orig := getImp(m)
		setFormation := objc.RegisterName("setDraggingFormation:")
		var last objc.ID
		imp := objc.NewIMP(func(self objc.ID, cmd objc.SEL, session objc.ID, context int) uint {
			if session != 0 && session != last {
				last = session
				session.Send(setFormation, nsDraggingFormationPile)
			}
			r, _, _ := purego.SyscallN(orig, uintptr(self), uintptr(cmd), uintptr(session), uintptr(context))
			return uint(r)
		})
		setImp(m, uintptr(imp))
	})
}
