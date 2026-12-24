//go:build darwin

package darwin

import (
	"image"
	"testing"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
)

// TestPileDraggedItems: the drag source's operation callback sets the pile
// formation on the session once, puts the leader on top, gives the items
// their cards, and still answers what MyGo's did.
func TestPileDraggedItems(t *testing.T) {
	if objc.GetClass("MyGoDragSource") != 0 {
		t.Skip("MyGo's class is loaded in this process")
	}
	// The cards become NSImages, from AppKit.
	if _, err := purego.Dlopen("/System/Library/Frameworks/AppKit.framework/AppKit", purego.RTLD_NOW|purego.RTLD_GLOBAL); err != nil {
		t.Fatal(err)
	}
	var calls int
	_, err := objc.RegisterClass("MyGoDragSource", objc.GetClass("NSObject"), nil, nil, []objc.MethodDef{{
		Cmd: objc.RegisterName("draggingSession:sourceOperationMaskForDraggingContext:"),
		Fn: func(self objc.ID, _ objc.SEL, session objc.ID, context int) uint {
			calls++
			return uint(16 + context)
		},
	}})
	if err != nil {
		t.Fatal(err)
	}
	var formations, leaders []int
	var enumerated int
	sessCls, err := objc.RegisterClass("PicmanFakeDragSession", objc.GetClass("NSObject"), nil, nil, []objc.MethodDef{{
		Cmd: objc.RegisterName("setDraggingFormation:"),
		Fn:  func(self objc.ID, _ objc.SEL, f int) { formations = append(formations, f) },
	}, {
		Cmd: objc.RegisterName("setDraggingLeaderIndex:"),
		Fn:  func(self objc.ID, _ objc.SEL, i int) { leaders = append(leaders, i) },
	}, {
		Cmd: objc.RegisterName("enumerateDraggingItemsWithOptions:forView:classes:searchOptions:usingBlock:"),
		Fn: func(self objc.ID, _ objc.SEL, opts int, view, classes, search objc.ID, block objc.Block) {
			enumerated++
			// No real items here: the block leaves a missing one alone.
			block.Invoke(objc.ID(0), 0, uintptr(0))
		},
	}})
	if err != nil {
		t.Fatal(err)
	}
	card := image.NewRGBA(image.Rect(0, 0, 8, 6))
	PileDraggedItems([]DragCard{{Img: card, Scale: 2}, {Img: card, Scale: 2}}, 1)
	src := objc.ID(objc.GetClass("MyGoDragSource")).Send(objc.RegisterName("new"))
	session := objc.ID(sessCls).Send(objc.RegisterName("new"))
	sel := objc.RegisterName("draggingSession:sourceOperationMaskForDraggingContext:")
	for ctx := 0; ctx < 2; ctx++ {
		if got := objc.Send[uint](src, sel, session, ctx); got != uint(16+ctx) {
			t.Fatalf("operations %d, want %d", got, 16+ctx)
		}
	}
	if calls != 2 {
		t.Fatalf("MyGo's callback ran %d times, want 2", calls)
	}
	if len(formations) != 1 || formations[0] != nsDraggingFormationPile {
		t.Fatalf("formations set: %v, want one pile", formations)
	}
	if len(leaders) != 1 || leaders[0] != 1 {
		t.Fatalf("leaders set: %v, want the second item once", leaders)
	}
	if enumerated != 1 {
		t.Fatalf("items given cards %d times, want once", enumerated)
	}
}
