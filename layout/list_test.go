// SPDX-License-Identifier: Unlicense OR MIT

package layout

import (
	"image"
	"testing"

	"github.com/Poseidoncode/loaves/f32"
	"github.com/Poseidoncode/loaves/io/event"
	"github.com/Poseidoncode/loaves/io/input"
	"github.com/Poseidoncode/loaves/io/pointer"
	"github.com/Poseidoncode/loaves/op"
)

func TestListPositionExtremes(t *testing.T) {
	var l List
	gtx := Context{
		Ops:         new(op.Ops),
		Constraints: Exact(image.Pt(20, 10)),
	}
	const n = 3
	layout := func(_ Context, idx int) Dimensions {
		if idx < 0 || idx >= n {
			t.Errorf("list index %d out of bounds [0;%d]", idx, n-1)
		}
		return Dimensions{}
	}
	l.Position.First = -1
	l.Layout(gtx, n, layout)
	l.Position.First = n + 1
	l.Layout(gtx, n, layout)
}

func TestEmptyList(t *testing.T) {
	var l List
	gtx := Context{
		Ops:         new(op.Ops),
		Constraints: Exact(image.Pt(20, 10)),
	}
	dims := l.Layout(gtx, 0, nil)
	if got, want := dims.Size, gtx.Constraints.Min; got != want {
		t.Errorf("got %v; want %v", got, want)
	}
}

func TestListScrollToEnd(t *testing.T) {
	l := List{
		ScrollToEnd: true,
	}
	gtx := Context{
		Ops:         new(op.Ops),
		Constraints: Exact(image.Pt(20, 10)),
	}
	l.Layout(gtx, 1, func(gtx Context, idx int) Dimensions {
		return Dimensions{
			Size: image.Pt(10, 10),
		}
	})
	if want, got := -10, l.Position.Offset; want != got {
		t.Errorf("got offset %d, want %d", got, want)
	}
}

func TestListPosition(t *testing.T) {
	_s := func(e ...event.Event) []event.Event { return e }
	r := new(input.Router)
	gtx := Context{
		Ops: new(op.Ops),
		Constraints: Constraints{
			Max: image.Pt(20, 10),
		},
		Source: r.Source(),
	}
	el := func(gtx Context, idx int) Dimensions {
		return Dimensions{Size: image.Pt(10, 10)}
	}
	for _, tc := range []struct {
		label  string
		num    int
		scroll []event.Event
		first  int
		count  int
		offset int
		last   int
	}{
		{label: "no item", last: 20},
		{label: "1 visible 0 hidden", num: 1, count: 1, last: 10},
		{label: "2 visible 0 hidden", num: 2, count: 2},
		{label: "2 visible 1 hidden", num: 3, count: 2},
		{
			label: "3 visible 0 hidden small scroll", num: 3, count: 3, offset: 5, last: -5,
			scroll: _s(
				pointer.Event{
					Source:   pointer.Mouse,
					Buttons:  pointer.ButtonPrimary,
					Kind:     pointer.Press,
					Position: f32.Pt(0, 0),
				},
				pointer.Event{
					Source: pointer.Mouse,
					Kind:   pointer.Scroll,
					Scroll: f32.Pt(5, 0),
				},
				pointer.Event{
					Source:   pointer.Mouse,
					Buttons:  pointer.ButtonPrimary,
					Kind:     pointer.Release,
					Position: f32.Pt(5, 0),
				},
			),
		},
		{
			label: "3 visible 0 hidden small scroll 2", num: 3, count: 3, offset: 3, last: -7,
			scroll: _s(
				pointer.Event{
					Source:   pointer.Mouse,
					Buttons:  pointer.ButtonPrimary,
					Kind:     pointer.Press,
					Position: f32.Pt(0, 0),
				},
				pointer.Event{
					Source: pointer.Mouse,
					Kind:   pointer.Scroll,
					Scroll: f32.Pt(3, 0),
				},
				pointer.Event{
					Source:   pointer.Mouse,
					Buttons:  pointer.ButtonPrimary,
					Kind:     pointer.Release,
					Position: f32.Pt(5, 0),
				},
			),
		},
		{
			label: "2 visible 1 hidden large scroll", num: 3, count: 2, first: 1,
			scroll: _s(
				pointer.Event{
					Source:   pointer.Mouse,
					Buttons:  pointer.ButtonPrimary,
					Kind:     pointer.Press,
					Position: f32.Pt(0, 0),
				},
				pointer.Event{
					Source: pointer.Mouse,
					Kind:   pointer.Scroll,
					Scroll: f32.Pt(10, 0),
				},
				pointer.Event{
					Source:   pointer.Mouse,
					Buttons:  pointer.ButtonPrimary,
					Kind:     pointer.Release,
					Position: f32.Pt(15, 0),
				},
			),
		},
	} {
		t.Run(tc.label, func(t *testing.T) {
			gtx.Ops.Reset()

			var list List
			// Initialize the list.
			list.Layout(gtx, tc.num, el)
			// Generate the scroll events.
			r.Frame(gtx.Ops)
			r.Queue(tc.scroll...)
			// Let the list process the events.
			list.Layout(gtx, tc.num, el)

			pos := list.Position
			if got, want := pos.First, tc.first; got != want {
				t.Errorf("List: invalid first position: got %v; want %v", got, want)
			}
			if got, want := pos.Count, tc.count; got != want {
				t.Errorf("List: invalid number of visible children: got %v; want %v", got, want)
			}
			if got, want := pos.Offset, tc.offset; got != want {
				t.Errorf("List: invalid first visible offset: got %v; want %v", got, want)
			}
			if got, want := pos.OffsetLast, tc.last; got != want {
				t.Errorf("List: invalid last visible offset: got %v; want %v", got, want)
			}
		})
	}
}

// A wheel turned back right after a turn away from either end moves the
// list back: how far it can scroll counts from where it is now, not from
// where it was before the last turn.
func TestListWheelBack(t *testing.T) {
	for _, axis := range []Axis{Horizontal, Vertical} {
		t.Run(axis.String(), func(t *testing.T) {
			l := List{Axis: axis}
			wheel := wheelTest(func(gtx Context) {
				l.Layout(gtx, 10, func(Context, int) Dimensions {
					return Dimensions{Size: image.Pt(40, 40)}
				})
			})
			for i, tc := range []struct{ turn, want int }{
				{30, 30},
				{-30, 0},
				{1000, 300},
				{-30, 270},
				{30, 300},
				{-1000, 0},
				{50, 50},
				{-80, 0},
			} {
				wheel(axis.Convert(image.Pt(tc.turn, 0)))
				if got := l.Position.First*40 + l.Position.Offset; got != tc.want {
					t.Fatalf("turn %d, by %d: the list is at %d, want %d", i, tc.turn, got, tc.want)
				}
			}
		})
	}
}

// What is left of a turn when a list reaches its end goes to the list
// around it, in the same turn.
func TestNestedListWheel(t *testing.T) {
	outer, inner := List{Axis: Vertical}, List{Axis: Vertical}
	wheel := wheelTest(func(gtx Context) {
		outer.Layout(gtx, 1, func(gtx Context, _ int) Dimensions {
			gtx.Constraints = Exact(image.Pt(100, 100))
			inner.Layout(gtx, 1, func(Context, int) Dimensions {
				return Dimensions{Size: image.Pt(100, 150)}
			})
			return Dimensions{Size: image.Pt(100, 200)}
		})
	})
	for i, tc := range []struct{ turn, inner, outer int }{
		{20, 20, 0},
		{60, 50, 30},
		{-80, 0, 0},
		{80, 50, 30},
		{-50, 0, 30},
		{-50, 0, 0},
	} {
		wheel(image.Pt(0, tc.turn))
		if in, out := inner.Position.Offset, outer.Position.Offset; in != tc.inner || out != tc.outer {
			t.Fatalf("turn %d, by %d: the lists are at %d and %d, want %d and %d", i, tc.turn, in, out, tc.inner, tc.outer)
		}
	}
}

// wheelTest lays out w in a view of 100 by 100 pixels, and returns a
// function that turns the wheel over its middle and lays it out again.
func wheelTest(w func(gtx Context)) func(turn image.Point) {
	r := new(input.Router)
	gtx := Context{
		Ops:         new(op.Ops),
		Constraints: Exact(image.Pt(100, 100)),
		Source:      r.Source(),
	}
	frame := func() {
		gtx.Ops.Reset()
		w(gtx)
		r.Frame(gtx.Ops)
	}
	frame()
	return func(turn image.Point) {
		r.Queue(pointer.Event{
			Kind:     pointer.Scroll,
			Source:   pointer.Mouse,
			Position: f32.Pt(50, 50),
			Scroll:   f32.Pt(float32(turn.X), float32(turn.Y)),
		})
		frame()
	}
}

func TestListGap(t *testing.T) {
	gtx := Context{
		Ops: new(op.Ops),
		Constraints: Constraints{
			Max: image.Pt(100, 20),
		},
	}

	// Two 10px children with 5px gap: total 25px.
	l := List{Gap: 5}
	dims := l.Layout(gtx, 2, func(gtx Context, idx int) Dimensions {
		return Dimensions{Size: image.Pt(10, 10)}
	})
	if got, exp := dims.Size.X, 25; got != exp {
		t.Errorf("two children with gap: got width %d, expected %d", got, exp)
	}

	// Three 10px children with 5px gap: total 40px.
	l = List{Gap: 5}
	dims = l.Layout(gtx, 3, func(gtx Context, idx int) Dimensions {
		return Dimensions{Size: image.Pt(10, 10)}
	})
	if got, exp := dims.Size.X, 40; got != exp {
		t.Errorf("three children with gap: got width %d, expected %d", got, exp)
	}

	// Single child: no gap.
	l = List{Gap: 5}
	dims = l.Layout(gtx, 1, func(gtx Context, idx int) Dimensions {
		return Dimensions{Size: image.Pt(10, 10)}
	})
	if got, exp := dims.Size.X, 10; got != exp {
		t.Errorf("single child with gap: got width %d, expected %d", got, exp)
	}

	// Zero children: no gap.
	l = List{Gap: 5}
	dims = l.Layout(gtx, 0, nil)
	if got, exp := dims.Size.X, 0; got != exp {
		t.Errorf("no children with gap: got width %d, expected %d", got, exp)
	}
}

func TestListGapVertical(t *testing.T) {
	gtx := Context{
		Ops: new(op.Ops),
		Constraints: Constraints{
			Max: image.Pt(20, 100),
		},
	}

	l := List{Axis: Vertical, Gap: 10}
	dims := l.Layout(gtx, 3, func(gtx Context, idx int) Dimensions {
		return Dimensions{Size: image.Pt(10, 15)}
	})
	// 3*15 + 2*10 = 65.
	if got, exp := dims.Size.Y, 65; got != exp {
		t.Errorf("vertical list with gap: got height %d, expected %d", got, exp)
	}
}

func TestListGapPosition(t *testing.T) {
	gtx := Context{
		Ops: new(op.Ops),
		Constraints: Constraints{
			Max: image.Pt(30, 20),
		},
	}

	// Viewport 30px, 5 children of 10px with 5px gap.
	// Children fill: 10, 10+5+10=25, 25+5+10=40 >= 30, so 3 visible (last partially).
	l := List{Gap: 5}
	l.Layout(gtx, 5, func(gtx Context, idx int) Dimensions {
		return Dimensions{Size: image.Pt(10, 10)}
	})
	if got, exp := l.Position.Count, 3; got != exp {
		t.Errorf("visible count with gap: got %d, expected %d", got, exp)
	}
	if got, exp := l.Position.First, 0; got != exp {
		t.Errorf("first with gap: got %d, expected %d", got, exp)
	}
	// OffsetLast = mainMax - size = 30 - 40 = -10.
	if got, exp := l.Position.OffsetLast, -10; got != exp {
		t.Errorf("offset last with gap: got %d, expected %d", got, exp)
	}
}

func TestExtraChildren(t *testing.T) {
	var l List
	l.Position.First = 1
	gtx := Context{
		Ops:         new(op.Ops),
		Constraints: Exact(image.Pt(10, 10)),
	}
	count := 0
	const all = 3
	l.Layout(gtx, all, func(gtx Context, idx int) Dimensions {
		count++
		return Dimensions{Size: image.Pt(10, 10)}
	})
	if count != all {
		t.Errorf("laid out %d of %d children", count, all)
	}
}
