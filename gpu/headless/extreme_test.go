// SPDX-License-Identifier: Unlicense OR MIT

package headless

import (
	"image"
	"image/color"
	"testing"

	"github.com/Poseidoncode/loaves/f32"
	"github.com/Poseidoncode/loaves/op"
	"github.com/Poseidoncode/loaves/op/clip"
	"github.com/Poseidoncode/loaves/op/paint"
)

// TestFillsUnderExtremeTransforms checks that transformations that leave
// nothing to see, or nothing but one color, end neither in a panic nor
// in an error.
func TestFillsUnderExtremeTransforms(t *testing.T) {
	t.Run("GPU", testExtremeTransforms)
	t.Run("CPU", func(t *testing.T) {
		t.Setenv("LOAVES_HEADLESS_CPU", "1")
		testExtremeTransforms(t)
	})
}

func testExtremeTransforms(t *testing.T) {
	w, release := newTestWindow(t)
	defer release()
	id := f32.AffineId()
	src := image.NewNRGBA(image.Rect(0, 0, 8, 8))
	for i := range src.Pix {
		src.Pix[i] = 0xff
	}
	smooth, sharp := paint.NewImageOp(src), paint.NewImageOp(src)
	sharp.Filter = paint.FilterNearest
	for _, s := range []float32{0, 1e-44, 1e-30, 1e-10, 1e10, 1e30, 3e38} {
		for _, tr := range []f32.Affine2D{
			id.Scale(f32.Point{}, f32.Pt(s, s)),
			id.Scale(f32.Point{}, f32.Pt(s, 1)),
			id.Scale(f32.Point{}, f32.Pt(1, s)),
			id.Scale(f32.Point{}, f32.Pt(s, s)).Rotate(f32.Point{}, 1),
			id.Scale(f32.Pt(50, 50), f32.Pt(s, s)).Rotate(f32.Pt(50, 50), 1),
		} {
			ops := new(op.Ops)
			st := op.Affine(tr).Push(ops)
			paint.Fill(ops, color.NRGBA{G: 0xff, A: 0xff})
			cl := clip.Ellipse(image.Rect(0, 0, 100, 100)).Push(ops)
			paint.LinearGradientOp{
				Stop1: f32.Pt(0, 0), Color1: color.NRGBA{A: 0xff},
				Stop2: f32.Pt(100, 100), Color2: color.NRGBA{R: 0xff, A: 0xff},
			}.Add(ops)
			paint.PaintOp{}.Add(ops)
			cl.Pop()
			for _, img := range []paint.ImageOp{smooth, sharp} {
				img.Add(ops)
				paint.PaintOp{}.Add(ops)
			}
			st.Pop()
			if err := w.Frame(ops); err != nil {
				t.Errorf("%v: %v", tr, err)
			}
		}
	}
}
