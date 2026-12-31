// SPDX-License-Identifier: Unlicense OR MIT

package headless

import (
	"image"
	"image/color"
	"math"
	"testing"

	"github.com/Poseidoncode/loaves/f32"
	"github.com/Poseidoncode/loaves/op"
	"github.com/Poseidoncode/loaves/op/clip"
	"github.com/Poseidoncode/loaves/op/paint"
)

// TestPathDrawnTwice draws a large path twice in a frame, among small
// paths whose vertices share a GPU buffer. Only the first use of a path
// in a frame carries its vertices; the second must use them, not its
// own commands.
func TestPathDrawnTwice(t *testing.T) {
	sz := image.Pt(320, 200)
	var shapes op.Ops
	m := op.Record(&shapes)
	var p clip.Path
	p.Begin(&shapes)
	p.MoveTo(f32.Pt(10, 100))
	for i := 1; i <= 300; i++ {
		p.LineTo(f32.Pt(10+float32(i), 100+60*float32(math.Sin(float64(i)/9))))
	}
	line := clip.Stroke{Path: p.End(), Width: 4}.Op().Push(&shapes)
	paint.PaintOp{}.Add(&shapes)
	line.Pop()
	wave := m.Stop()

	small := func(ops *op.Ops) {
		for i := 0; i < 12; i++ {
			r := image.Rect(5+i*25, 5, 25+i*25, 25)
			paint.FillShape(ops, color.NRGBA{G: 0xa0, A: 0xff}, clip.RRect{Rect: r, SE: 6, NW: 3}.Op(ops))
		}
	}
	render := func(twice bool) *image.RGBA {
		w, err := NewWindow(sz.X, sz.Y)
		if err != nil {
			t.Skipf("headless windows not supported: %v", err)
		}
		defer w.Release()
		var ops op.Ops
		small(&ops)
		if twice {
			paint.ColorOp{Color: color.NRGBA{R: 0xff, A: 0xff}}.Add(&ops)
			wave.Add(&ops)
		}
		paint.ColorOp{Color: color.NRGBA{B: 0xff, A: 0xff}}.Add(&ops)
		wave.Add(&ops)
		if err := w.Frame(&ops); err != nil {
			t.Fatal(err)
		}
		img := image.NewRGBA(image.Rectangle{Max: sz})
		if err := w.Screenshot(img); err != nil {
			t.Fatal(err)
		}
		return img
	}
	want, got := render(false), render(true)
	bad := 0
	for i := 0; i < len(got.Pix); i += 4 {
		// Antialiased edges of the red line may show under the blue.
		if d := int(got.Pix[i+1]) - int(want.Pix[i+1]); d > 8 || d < -8 {
			bad++
		}
		if d := int(got.Pix[i+2]) - int(want.Pix[i+2]); d > 8 || d < -8 {
			bad++
		}
	}
	if bad > 0 {
		t.Errorf("%d pixel channels differ from the path drawn once", bad)
	}
}
