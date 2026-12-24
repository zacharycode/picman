//go:build darwin

package darwin

import (
	"bytes"
	"image"
	"image/png"
	"sync"
	"unsafe"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
)

// nsDraggingFormationPile gathers the items of a drag into a pile under
// the pointer, as Finder does, with the count of them on it.
const nsDraggingFormationPile = 2

// DragCard is the picture of one dragged file in the pile: Img at Scale
// pixels per point.
type DragCard struct {
	Img   *image.RGBA
	Scale float64
}

type pilePoint struct{ X, Y float64 }
type pileSize struct{ W, H float64 }
type pileRect struct {
	Origin pilePoint
	Size   pileSize
}

var (
	pileOnce sync.Once
	pileMu   sync.Mutex
	// pileCards are the pictures of the next drag's files, in order; the
	// one at pileLeader shows on top.
	pileCards  []DragCard
	pileLeader int
	// pileImages are the NSImages of the drag shown last, kept until the next.
	pileImages []objc.ID

	msgFrame    func(id objc.ID, sel objc.SEL) pileRect
	msgSetFrame func(id objc.ID, sel objc.SEL, frame pileRect, contents objc.ID)
	msgSetSize  func(id objc.ID, sel objc.SEL, size pileSize)
)

// PileDraggedItems makes the next drag the window starts gather its items
// into a pile under the pointer, animated by the system, item i shown as
// cards[i], sharp on Retina screens, and cards[leader] on top. MyGo gives every item the same picture and asks
// no formation, so its drag source's first callback of a drag sets both
// before handing over. Call it on the main thread as the drag starts.
func PileDraggedItems(cards []DragCard, leader int) {
	pileOnce.Do(installPile)
	pileMu.Lock()
	pileCards, pileLeader = cards, leader
	pileMu.Unlock()
}

func installPile() {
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
	purego.RegisterLibFunc(&msgFrame, lib, "objc_msgSend")
	purego.RegisterLibFunc(&msgSetFrame, lib, "objc_msgSend")
	purego.RegisterLibFunc(&msgSetSize, lib, "objc_msgSend")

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
			showCards(session)
		}
		r, _, _ := purego.SyscallN(orig, uintptr(self), uintptr(cmd), uintptr(session), uintptr(context))
		return uint(r)
	})
	setImp(m, uintptr(imp))
}

// showCards gives each item of session its own card, the same middle as
// the picture MyGo gave it, and puts the leader's on top.
func showCards(session objc.ID) {
	pileMu.Lock()
	cards, leader := pileCards, pileLeader
	pileCards = nil
	pileMu.Unlock()
	for _, im := range pileImages {
		im.Send(objc.RegisterName("release"))
	}
	pileImages = pileImages[:0]
	type shown struct {
		im   objc.ID
		size pileSize
	}
	made := map[*image.RGBA]shown{}
	var images []shown
	for _, c := range cards {
		s, ok := made[c.Img]
		if !ok {
			if im := nsImageOf(c); im != 0 {
				pileImages = append(pileImages, im)
				s = shown{im, pileSize{float64(c.Img.Rect.Dx()) / c.Scale, float64(c.Img.Rect.Dy()) / c.Scale}}
			}
			made[c.Img] = s
		}
		images = append(images, s)
	}
	if len(pileImages) == 0 {
		return
	}
	if leader > 0 && leader < len(cards) {
		session.Send(objc.RegisterName("setDraggingLeaderIndex:"), leader)
	}
	frameSel := objc.RegisterName("draggingFrame")
	setSel := objc.RegisterName("setDraggingFrame:contents:")
	block := objc.NewBlock(func(_ objc.Block, item objc.ID, idx int, stop uintptr) {
		if item == 0 || idx < 0 || idx >= len(images) || images[idx].im == 0 {
			return
		}
		s := images[idx]
		old := msgFrame(item, frameSel)
		mid := pilePoint{old.Origin.X + old.Size.W/2, old.Origin.Y + old.Size.H/2}
		msgSetFrame(item, setSel, pileRect{pilePoint{mid.X - s.size.W/2, mid.Y - s.size.H/2}, s.size}, s.im)
	})
	defer block.Release()
	classes := objc.ID(objc.GetClass("NSArray")).Send(objc.RegisterName("arrayWithObject:"), objc.ID(objc.GetClass("NSPasteboardItem")))
	search := objc.ID(objc.GetClass("NSDictionary")).Send(objc.RegisterName("dictionary"))
	session.Send(objc.RegisterName("enumerateDraggingItemsWithOptions:forView:classes:searchOptions:usingBlock:"),
		0, objc.ID(0), classes, search, block)
}

// nsImageOf is c as a retained NSImage sized in points.
func nsImageOf(c DragCard) objc.ID {
	if c.Img == nil || c.Scale <= 0 {
		return 0
	}
	var b bytes.Buffer
	if png.Encode(&b, c.Img) != nil {
		return 0
	}
	data := objc.ID(objc.GetClass("NSData")).Send(objc.RegisterName("dataWithBytes:length:"), unsafe.Pointer(&b.Bytes()[0]), b.Len())
	im := objc.ID(objc.GetClass("NSImage")).Send(objc.RegisterName("alloc")).Send(objc.RegisterName("initWithData:"), data)
	if im == 0 {
		return 0
	}
	msgSetSize(im, objc.RegisterName("setSize:"), pileSize{float64(c.Img.Rect.Dx()) / c.Scale, float64(c.Img.Rect.Dy()) / c.Scale})
	return im
}
