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

// TestGradientUnderTransforms checks that a gradient goes with what it
// fills when that is moved, scaled, rotated or sheared, with both
// renderers.
func TestGradientUnderTransforms(t *testing.T) {
	const size = 200
	center := f32.Pt(size/2, size/2)
	id := f32.AffineId()
	for _, r := range []struct{ name, cpu string }{{"GPU", ""}, {"CPU", "1"}} {
		t.Run(r.name, func(t *testing.T) {
			if r.cpu == "" {
				skipCPU(t)
			} else {
				t.Setenv("LOAVES_HEADLESS_CPU", r.cpu)
			}
			w, err := NewWindow(size, size)
			if err != nil {
				t.Skipf("no headless window: %v", err)
			}
			defer w.Release()
			for _, c := range []struct {
				name string
				t    f32.Affine2D
			}{
				{"none", id},
				{"offset", id.Offset(f32.Pt(10, 20))},
				{"half a pixel", id.Offset(f32.Pt(10.5, 20.5))},
				{"twice as large", id.Scale(f32.Point{}, f32.Pt(2, 2))},
				{"half as large", id.Scale(center, f32.Pt(.5, .5))},
				{"a pressed button", id.Scale(center, f32.Pt(.98, .98))},
				{"mirrored", id.Scale(center, f32.Pt(-1, 1))},
				{"a quarter turn", id.Rotate(center, math.Pi/2)},
				{"30 degrees", id.Rotate(center, math.Pi/6)},
				{"sheared", id.Shear(f32.Point{}, .5, 0)},
				{"all of them", id.Scale(center, f32.Pt(1.3, .7)).Rotate(center, 1).Offset(f32.Pt(3.3, -7.7))},
			} {
				ops := new(op.Ops)
				paint.Fill(ops, color.NRGBA{A: 0xff})
				tr := op.Affine(c.t).Push(ops)
				cl := clip.Rect(image.Rect(50, 50, 150, 150)).Push(ops)
				paint.LinearGradientOp{
					Stop1: f32.Pt(50, 0), Color1: color.NRGBA{A: 0xff},
					Stop2: f32.Pt(150, 0), Color2: color.NRGBA{R: 0xff, A: 0xff},
				}.Add(ops)
				paint.PaintOp{}.Add(ops)
				cl.Pop()
				tr.Pop()
				if err := w.Frame(ops); err != nil {
					t.Fatal(err)
				}
				img := image.NewRGBA(image.Rect(0, 0, size, size))
				if err := w.Screenshot(img); err != nil {
					t.Fatal(err)
				}
				// The red of a pixel tells where between the stops it is.
				back := c.t.Invert()
				worst, n := 0.0, 0
				var at image.Point
				for y := range size {
					for x := range size {
						p := back.Transform(f32.Pt(float32(x)+.5, float32(y)+.5))
						if p.X < 53 || p.X > 147 || p.Y < 53 || p.Y > 147 {
							continue // the edge, or beyond
						}
						n++
						if d := math.Abs(linear(img.RGBAAt(x, y).R) - float64(p.X-50)/100); d > worst {
							worst, at = d, image.Pt(x, y)
						}
					}
				}
				// Eight bits alone make 0.0045 near red.
				if n < 1000 || worst > .01 {
					t.Errorf("%s: off by %.3f of the gradient's length at %v, %d pixels", c.name, worst, at, n)
				}
			}
		})
	}
}

// linear returns the light of an sRGB level, from 0 to 1.
func linear(level uint8) float64 {
	v := float64(level) / 255
	if v <= .04045 {
		return v / 12.92
	}
	return math.Pow((v+.055)/1.055, 2.4)
}
