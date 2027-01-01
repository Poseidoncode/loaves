// SPDX-License-Identifier: Unlicense OR MIT

package gpu

import (
	"image"
	"image/color"
	"testing"

	"github.com/Poseidoncode/loaves/f32"
	"github.com/Poseidoncode/loaves/op"
	"github.com/Poseidoncode/loaves/op/clip"
	"github.com/Poseidoncode/loaves/op/paint"
)

// TestPathsOfFills checks that only what has an edge of its own costs a
// path: colors and gradients fill their clip under any transformation.
func TestPathsOfFills(t *testing.T) {
	id := f32.AffineId()
	area := image.Rect(10, 10, 60, 40)
	fill := func(o *op.Ops) { paint.Fill(o, color.NRGBA{G: 0xff, A: 0xff}) }
	gradient := func(o *op.Ops) {
		paint.LinearGradientOp{
			Color1: color.NRGBA{A: 0xff},
			Stop2:  f32.Pt(50, 0), Color2: color.NRGBA{R: 0xff, A: 0xff},
		}.Add(o)
		paint.PaintOp{}.Add(o)
	}
	img := paint.NewImageOp(image.NewNRGBA(image.Rect(0, 0, 80, 80)))
	picture := func(o *op.Ops) {
		img.Add(o)
		paint.PaintOp{}.Add(o)
	}
	rect := func(draw func(*op.Ops)) func(*op.Ops) {
		return func(o *op.Ops) {
			defer clip.Rect(area).Push(o).Pop()
			draw(o)
		}
	}
	for _, tc := range []struct {
		name  string
		t     f32.Affine2D
		draw  func(*op.Ops)
		paths int
	}{
		{"color", id, fill, 0},
		{"color, turned", id.Rotate(f32.Point{}, 1), fill, 0},
		{"color, scaled", id.Scale(f32.Point{}, f32.Pt(.98, .98)), fill, 0},
		{"color, half a pixel along", id.Offset(f32.Pt(.5, .5)), fill, 0},
		{"gradient, turned", id.Rotate(f32.Point{}, 1), gradient, 0},
		{"color in a rectangle", id, rect(fill), 0},
		{"color in a rectangle, turned", id.Rotate(f32.Point{}, .1), rect(fill), 1},
		{"gradient in a rectangle, turned", id.Rotate(f32.Point{}, .1), rect(gradient), 1},
		{"image", id, picture, 0},
		{"image, turned", id.Rotate(f32.Point{}, .1), picture, 1},
		{"image in a rectangle, turned", id.Rotate(f32.Point{}, .1), rect(picture), 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			o := new(op.Ops)
			st := op.Affine(tc.t).Push(o)
			tc.draw(o)
			st.Pop()
			var d drawOps
			d.pathCache = newOpCache()
			viewport := image.Pt(200, 200)
			d.reset(viewport)
			d.collect(o, viewport)
			if got := len(d.pathOps); got != tc.paths {
				t.Errorf("%d paths, want %d", got, tc.paths)
			}
			if d.clear == (len(d.imageOps) > 0) {
				t.Errorf("clear %v with %d things to draw, want one of them", d.clear, len(d.imageOps))
			}
		})
	}
}
