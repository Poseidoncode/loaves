// SPDX-License-Identifier: Unlicense OR MIT

package widget_test

import (
	"image"
	"testing"

	"github.com/Poseidoncode/loaves/font"
	"github.com/Poseidoncode/loaves/font/gofont"
	"github.com/Poseidoncode/loaves/io/input"
	"github.com/Poseidoncode/loaves/layout"
	"github.com/Poseidoncode/loaves/op"
	"github.com/Poseidoncode/loaves/text"
	"github.com/Poseidoncode/loaves/unit"
	"github.com/Poseidoncode/loaves/widget"
)

// Hit is the inverse of Regions: the middle of a position's caret finds it.
func TestEditorHit(t *testing.T) {
	var r input.Router
	gtx := layout.Context{Ops: new(op.Ops), Source: r.Source(), Constraints: layout.Exact(image.Pt(400, 200))}
	shaper := text.NewShaper(text.NoSystemFonts(), text.WithCollection(gofont.Collection()))
	e := new(widget.Editor)
	e.SetText("hello world\nsecond line")
	e.Layout(gtx, shaper, gofont.Collection()[0].Font, unit.Sp(16), op.CallOp{}, op.CallOp{})
	var buf []widget.Region
	for i := 0; i <= e.Len(); i++ {
		buf = e.Regions(i, i, buf)
		if len(buf) != 1 {
			t.Fatalf("position %d has %d carets", i, len(buf))
		}
		b := buf[0].Bounds
		if got := e.Hit(image.Pt(b.Min.X, (b.Min.Y+b.Max.Y)/2)); got != i {
			t.Errorf("hit on the caret of %d gave %d", i, got)
		}
	}
	if got := e.Hit(image.Pt(399, 1)); got != 11 {
		t.Errorf("past the end of the first line: %d, want 11", got)
	}
	// Cut reports the change with the next Update, as the shortcut does.
	e.SetCaret(0, 6)
	e.Cut(gtx)
	if got := e.Text(); got != "world\nsecond line" {
		t.Errorf("after Cut: %q", got)
	}
	if ev, ok := e.Update(gtx); !ok {
		t.Error("no event after Cut")
	} else if _, ok := ev.(widget.ChangeEvent); !ok {
		t.Errorf("event after Cut is %T", ev)
	}
	e.ReadOnly = true
	e.SetCaret(0, 5)
	e.Cut(gtx)
	if got := e.Text(); got != "world\nsecond line" {
		t.Errorf("Cut changed a read only editor: %q", got)
	}
}

func TestEditorCaretBoundsIsWhereHitFinds(t *testing.T) {
	e := new(widget.Editor)
	e.SetText("one two\nthree")
	gtx := layout.Context{
		Ops:         new(op.Ops),
		Constraints: layout.Exact(image.Pt(200, 100)),
		Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
	}
	e.Layout(gtx, text.NewShaper(text.NoSystemFonts(), text.WithCollection(gofont.Collection())), font.Font{}, 16, op.CallOp{}, op.CallOp{})
	for pos := 0; pos <= e.Len(); pos++ {
		b := e.CaretBounds(pos)
		if b.Dx() != 0 || b.Dy() <= 0 {
			t.Fatalf("caret %d: %v", pos, b)
		}
		if got := e.Hit(image.Pt(b.Min.X, (b.Min.Y+b.Max.Y)/2)); got != pos {
			t.Errorf("Hit at caret %d gave %d", pos, got)
		}
	}
}
