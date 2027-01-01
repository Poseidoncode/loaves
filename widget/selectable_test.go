package widget

import (
	"fmt"
	"image"
	"strings"
	"testing"
	"time"

	"github.com/Poseidoncode/loaves/f32"
	"github.com/Poseidoncode/loaves/font"
	"github.com/Poseidoncode/loaves/font/gofont"
	"github.com/Poseidoncode/loaves/io/input"
	"github.com/Poseidoncode/loaves/io/key"
	"github.com/Poseidoncode/loaves/io/pointer"
	"github.com/Poseidoncode/loaves/layout"
	"github.com/Poseidoncode/loaves/op"
	"github.com/Poseidoncode/loaves/text"
	"github.com/Poseidoncode/loaves/unit"
)

func TestSelectableZeroValue(t *testing.T) {
	var s Selectable
	if s.Text() != "" {
		t.Errorf("expected zero value to have no text, got %q", s.Text())
	}
	if start, end := s.Selection(); start != 0 || end != 0 {
		t.Errorf("expected start=0, end=0, got start=%d, end=%d", start, end)
	}
	if selected := s.SelectedText(); selected != "" {
		t.Errorf("expected selected text to be \"\", got %q", selected)
	}
	s.SetCaret(5, 5)
	if start, end := s.Selection(); start != 0 || end != 0 {
		t.Errorf("expected start=0, end=0, got start=%d, end=%d", start, end)
	}
}

// Verify that an existing selection is dismissed when you press arrow keys.
func TestSelectableMove(t *testing.T) {
	r := new(input.Router)
	gtx := layout.Context{
		Ops:    new(op.Ops),
		Locale: english,
		Source: r.Source(),
	}
	cache := text.NewShaper(text.NoSystemFonts(), text.WithCollection(gofont.Collection()))
	fnt := font.Font{}
	fontSize := unit.Sp(10)

	str := `0123456789`

	// Layout once to populate e.lines and get focus.
	s := new(Selectable)

	gtx.Execute(key.FocusCmd{Tag: s})
	s.SetText(str)
	// Set up selection so the Selectable filters for all 4 directional keys.
	s.Layout(gtx, cache, font.Font{}, fontSize, op.CallOp{}, op.CallOp{})
	r.Frame(gtx.Ops)
	s.SetCaret(3, 6)
	s.Layout(gtx, cache, font.Font{}, fontSize, op.CallOp{}, op.CallOp{})
	r.Frame(gtx.Ops)
	s.Layout(gtx, cache, font.Font{}, fontSize, op.CallOp{}, op.CallOp{})
	r.Frame(gtx.Ops)

	for _, keyName := range []key.Name{key.NameLeftArrow, key.NameRightArrow, key.NameUpArrow, key.NameDownArrow} {
		// Select 345
		s.SetCaret(3, 6)
		if start, end := s.Selection(); start != 3 || end != 6 {
			t.Errorf("expected start=%d, end=%d, got start=%d, end=%d", 3, 6, start, end)
		}
		if expected, got := "345", s.SelectedText(); expected != got {
			t.Errorf("KeyName %s, expected %q, got %q", keyName, expected, got)
		}

		// Press the key
		r.Queue(key.Event{State: key.Press, Name: keyName})
		s.SetText(str)
		s.Layout(gtx, cache, fnt, fontSize, op.CallOp{}, op.CallOp{})
		r.Frame(gtx.Ops)

		if expected, got := "", s.SelectedText(); expected != got {
			t.Errorf("KeyName %s, expected %q, got %q", keyName, expected, got)
		}
	}
}

func TestSelectableConfigurations(t *testing.T) {
	gtx := layout.Context{
		Ops:         new(op.Ops),
		Constraints: layout.Exact(image.Pt(300, 300)),
		Locale:      english,
	}
	cache := text.NewShaper(text.NoSystemFonts(), text.WithCollection(gofont.Collection()))
	fontSize := unit.Sp(10)
	font := font.Font{}
	sentence := "\n\n\n\n\n\n\n\n\n\n\n\nthe quick brown fox jumps over the lazy dog"

	for _, alignment := range []text.Alignment{text.Start, text.Middle, text.End} {
		for _, zeroMin := range []bool{true, false} {
			t.Run(fmt.Sprintf("Alignment: %v ZeroMinConstraint: %v", alignment, zeroMin), func(t *testing.T) {
				defer func() {
					if err := recover(); err != nil {
						t.Error(err)
					}
				}()
				if zeroMin {
					gtx.Constraints.Min = image.Point{}
				} else {
					gtx.Constraints.Min = gtx.Constraints.Max
				}
				s := new(Selectable)
				s.Alignment = alignment
				s.SetText(sentence)
				interactiveDims := s.Layout(gtx, cache, font, fontSize, op.CallOp{}, op.CallOp{})
				staticDims := Label{Alignment: alignment}.Layout(gtx, cache, font, fontSize, sentence, op.CallOp{})

				if interactiveDims != staticDims {
					t.Errorf("expected consistent dimensions, static returned %#+v, interactive returned %#+v", staticDims, interactiveDims)
				}
			})
		}
	}
}

// A finger that moves over a selectable text scrolls the list around it,
// also when it doesn't move straight, and the mouse selects.
func TestSelectableInList(t *testing.T) {
	shaper := text.NewShaper(text.NoSystemFonts(), text.WithCollection(gofont.Collection()))
	for _, src := range []pointer.Source{pointer.Touch, pointer.Mouse} {
		for _, dx := range []float32{0, 20, 60, 120} {
			var s Selectable
			s.SetText(strings.Repeat("The oven ran hot today.\n", 100))
			list := layout.List{Axis: layout.Vertical}
			r := new(input.Router)
			start := time.Now()
			gtx := layout.Context{
				Ops:         new(op.Ops),
				Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
				Constraints: layout.Exact(image.Pt(200, 200)),
				Locale:      english,
				Source:      r.Source(),
				Now:         start,
			}
			frame := func() {
				gtx.Ops.Reset()
				list.Layout(gtx, 1, func(gtx layout.Context, _ int) layout.Dimensions {
					return s.Layout(gtx, shaper, font.Font{}, 12, op.CallOp{}, op.CallOp{})
				})
				r.Frame(gtx.Ops)
			}
			frame()
			point := func(k pointer.Kind, x, y float32) {
				gtx.Now = gtx.Now.Add(16 * time.Millisecond)
				ev := pointer.Event{Kind: k, Source: src, Position: f32.Pt(x, y), Time: gtx.Now.Sub(start)}
				if src == pointer.Mouse {
					ev.Buttons = pointer.ButtonPrimary
				}
				r.Queue(ev)
				frame()
			}
			point(pointer.Press, 20, 150)
			for i := float32(1); i <= 50; i++ {
				point(pointer.Move, 20+i*dx/50, 150-i*2)
			}
			a, b := s.Selection()
			if src == pointer.Touch && (list.Position.Offset != 100 || a != b) {
				t.Errorf("a finger moved by %g, -100: the list scrolled by %d, want 100, and %d to %d are selected", dx, list.Position.Offset, a, b)
			}
			if src == pointer.Mouse && (list.Position.Offset != 0 || a == b) {
				t.Errorf("the mouse moved by %g, -100: the list scrolled by %d, want 0, and %d to %d are selected", dx, list.Position.Offset, a, b)
			}
		}
	}
}
