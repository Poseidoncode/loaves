// SPDX-License-Identifier: Unlicense OR MIT

package input

import (
	"image"
	"testing"

	"github.com/Poseidoncode/loaves/f32"
	"github.com/Poseidoncode/loaves/io/pointer"
	"github.com/Poseidoncode/loaves/op"
)

// A pen hovers like a mouse: moves without a press reach the area under
// it, and its pressure and tilt come through.
func TestPenHover(t *testing.T) {
	var ops op.Ops
	var r Router
	tag := new(int)
	f := addPointerHandler(&r, &ops, tag, image.Rect(0, 0, 100, 100))
	r.Frame(&ops)
	r.Queue(
		pointer.Event{Kind: pointer.Move, Source: pointer.Pen, Position: f32.Pt(10, 10)},
		pointer.Event{Kind: pointer.Move, Source: pointer.Pen, Position: f32.Pt(20, 10)},
	)
	assertEventPointerTypeSequence(t, events(&r, -1, f), pointer.Enter, pointer.Move, pointer.Move)
	r.Queue(
		pointer.Event{Kind: pointer.Press, Source: pointer.Pen, Buttons: pointer.ButtonPrimary, Position: f32.Pt(20, 10), Pressure: 0.25},
		pointer.Event{Kind: pointer.Move, Source: pointer.Pen, Buttons: pointer.ButtonPrimary, Position: f32.Pt(30, 10), Pressure: 0.75, Tilt: f32.Pt(10, -20)},
	)
	evs := events(&r, -1, f)
	assertEventPointerTypeSequence(t, evs, pointer.Press, pointer.Drag)
	if e := evs[1].(pointer.Event); e.Pressure != 0.75 || e.Tilt != f32.Pt(10, -20) || e.Source != pointer.Pen {
		t.Errorf("drag event %+v", e)
	}
	// A touch that ends leaves.
	r.Queue(pointer.Event{Kind: pointer.Release, Source: pointer.Pen, Position: f32.Pt(30, 10)})
	r.Queue(pointer.Event{Kind: pointer.Move, Source: pointer.Pen, Position: f32.Pt(40, 10)})
	assertEventPointerTypeSequence(t, events(&r, -1, f), pointer.Release, pointer.Move)
}
