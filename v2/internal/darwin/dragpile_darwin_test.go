//go:build darwin

package darwin

import (
	"testing"

	"github.com/ebitengine/purego/objc"
)

// TestPileDraggedItems: the drag source's operation callback sets the pile
// formation on the session once, and still answers what MyGo's did.
func TestPileDraggedItems(t *testing.T) {
	if objc.GetClass("MyGoDragSource") != 0 {
		t.Skip("MyGo's class is loaded in this process")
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
	var formations []int
	sessCls, err := objc.RegisterClass("PicmanFakeDragSession", objc.GetClass("NSObject"), nil, nil, []objc.MethodDef{{
		Cmd: objc.RegisterName("setDraggingFormation:"),
		Fn:  func(self objc.ID, _ objc.SEL, f int) { formations = append(formations, f) },
	}})
	if err != nil {
		t.Fatal(err)
	}
	PileDraggedItems()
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
}
