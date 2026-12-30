// SPDX-License-Identifier: Unlicense OR MIT

package gpu_test

import (
	"image"
	"image/color"
	"math"
	"testing"

	"github.com/Poseidoncode/loaves/f32"
	"github.com/Poseidoncode/loaves/gpu"
	"github.com/Poseidoncode/loaves/gpu/headless"
	"github.com/Poseidoncode/loaves/op"
	"github.com/Poseidoncode/loaves/op/clip"
	"github.com/Poseidoncode/loaves/op/paint"
)

// TestPartialFramesMatchFull draws frames that change in small ways,
// which the renderer draws only in part, and checks every frame against
// the same frame drawn whole by a new renderer. It also checks that the
// small changes were drawn in part and that frames without a change
// draw nothing.
func TestPartialFramesMatchFull(t *testing.T) {
	// The target texture doesn't keep a frame the renderer can tell
	// of, so the renderer draws through a texture of its own.
	t.Setenv("LOAVES_PARTIALCOPY", "1")
	sz := image.Pt(500, 360)
	var regions []image.Rectangle
	gpu.SetPartialHook(func(r image.Rectangle) { regions = append(regions, r) })
	defer gpu.SetPartialHook(nil)

	newImage := func(w, h, seed int) paint.ImageOp {
		img := image.NewRGBA(image.Rect(0, 0, w, h))
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				img.Set(x, y, color.RGBA{R: uint8(x * 255 / w), G: uint8(y * 255 / h), B: uint8(seed * 50), A: 0xff})
			}
		}
		return paint.NewImageOp(img)
	}
	pic1, pic2 := newImage(40, 30, 1), newImage(40, 30, 2)
	// Shapes recorded once.
	var shapes op.Ops
	var lasting []op.CallOp
	for i := 0; i < 16; i++ {
		m := op.Record(&shapes)
		r := image.Rect(0, 0, 30+i*4, 20+i*3)
		paint.FillShape(&shapes, color.NRGBA{R: uint8(30 * i), G: 0x70, B: 0xb0, A: 0xff},
			clip.RRect{Rect: r, SE: i, NW: i / 2, NE: 4, SW: 2}.Op(&shapes))
		lasting = append(lasting, m.Stop())
	}
	// Shapes recorded anew in every frame, the same each time.
	fresh := func(ops *op.Ops) {
		for i := 0; i < 8; i++ {
			r := image.Rect(260+i*25, 20+i*10, 300+i*25, 50+i*10)
			paint.FillShape(ops, color.NRGBA{G: uint8(20 * i), B: 0x80, A: 0xc0}, clip.Ellipse(r).Op(ops))
			rr := clip.UniformRRect(r.Add(image.Pt(0, 160)), 6)
			paint.FillShape(ops, color.NRGBA{R: 0x50, A: 0xff}, clip.Stroke{Path: rr.Path(ops), Width: 1.5}.Op())
		}
	}
	build := func(ops *op.Ops, frame int) {
		ops.Reset()
		paint.Fill(ops, color.NRGBA{R: 0xfa, G: 0xfa, B: 0xf5, A: 0xff})
		for i, c := range lasting {
			st := op.Offset(image.Pt(10+(i%4)*60, 10+(i/4)*50)).Push(ops)
			c.Add(ops)
			st.Pop()
		}
		fresh(ops)
		// A gradient.
		{
			st := clip.Rect(image.Rect(20, 250, 220, 290)).Push(ops)
			paint.LinearGradientOp{Stop1: f32.Pt(20, 0), Color1: color.NRGBA{R: 0xff, A: 0xff},
				Stop2: f32.Pt(220, 0), Color2: color.NRGBA{B: 0xff, A: 0xff}}.Add(ops)
			paint.PaintOp{}.Add(ops)
			st.Pop()
		}
		// Images: plain, scaled and turned, the first swapped for
		// another on some frames.
		pic := pic1
		if frame >= 22 && frame < 25 {
			pic = pic2
		}
		st := op.Offset(image.Pt(240, 300)).Push(ops)
		pic.Add(ops)
		paint.PaintOp{}.Add(ops)
		st.Pop()
		tr := f32.AffineId().Scale(f32.Point{}, f32.Pt(1.5, 1.5)).Rotate(f32.Point{}, 0.3).Offset(f32.Pt(330, 290))
		st = op.Affine(tr).Push(ops)
		pic1.Add(ops)
		paint.PaintOp{}.Add(ops)
		st.Pop()
		// A translucent group, its opacity changing once.
		opacity := float32(0.6)
		if frame >= 20 {
			opacity = 0.4
		}
		o := paint.PushOpacity(ops, opacity)
		paint.FillShape(ops, color.NRGBA{G: 0xa0, A: 0xff}, clip.Ellipse(image.Rect(400, 250, 470, 320)).Op(ops))
		paint.FillShape(ops, color.NRGBA{R: 0xa0, A: 0xff}, clip.Rect(image.Rect(430, 280, 490, 340)).Op())
		o.Pop()
		// Small changes.
		x := 20
		if frame >= 2 && frame < 26 {
			x = 20 + frame*3
		}
		paint.FillShape(ops, color.NRGBA{R: 0xff, G: 0x80, A: 0xff}, clip.Rect(image.Rect(x, 330, x+12, 342)).Op())
		col := color.NRGBA{R: 0x20, G: 0x20, B: 0x20, A: 0xff}
		if frame >= 5 && frame < 9 {
			col = color.NRGBA{R: 0xd0, G: 0x10, B: 0x10, A: 0xff}
		}
		paint.FillShape(ops, col, clip.UniformRRect(image.Rect(200, 200, 240, 230), 8).Op(ops))
		if frame >= 12 && frame < 15 {
			paint.FillShape(ops, color.NRGBA{B: 0xff, A: 0x80}, clip.Ellipse(image.Rect(100, 180, 150, 230)).Op(ops))
		}
		// A shape that changes inside the same bounds, with the same
		// color.
		radius := 2
		if frame >= 10 && frame < 12 {
			radius = 14
		}
		paint.FillShape(ops, color.NRGBA{R: 0x30, G: 0x30, B: 0x90, A: 0xff},
			clip.UniformRRect(image.Rect(300, 120, 340, 150), radius).Op(ops))
		// Two overlapping translucent squares that swap order.
		a := func() {
			paint.FillShape(ops, color.NRGBA{R: 0xff, A: 0x90}, clip.Rect(image.Rect(150, 300, 190, 340)).Op())
		}
		b := func() {
			paint.FillShape(ops, color.NRGBA{G: 0xff, A: 0x90}, clip.Rect(image.Rect(165, 310, 205, 350)).Op())
		}
		if frame >= 16 && frame < 19 {
			b()
			a()
		} else {
			a()
			b()
		}
		// A fractional move.
		dx := float32(0)
		if frame >= 25 {
			dx = 0.4
		}
		st = op.Affine(f32.AffineId().Offset(f32.Pt(60+dx, 200))).Push(ops)
		paint.FillShape(ops, color.NRGBA{R: 0x40, G: 0x90, A: 0xff}, clip.Ellipse(image.Rect(0, 0, 30, 30)).Op(ops))
		st.Pop()
	}
	const frames = 30
	var want []*image.RGBA
	for frame := 0; frame < frames; frame++ {
		w, err := headless.NewWindow(sz.X, sz.Y)
		if err != nil {
			t.Skipf("headless windows not supported: %v", err)
		}
		var ops op.Ops
		build(&ops, frame)
		if err := w.Frame(&ops); err != nil {
			t.Fatal(err)
		}
		img := image.NewRGBA(image.Rectangle{Max: sz})
		if err := w.Screenshot(img); err != nil {
			t.Fatal(err)
		}
		w.Release()
		want = append(want, img)
	}
	w, err := headless.NewWindow(sz.X, sz.Y)
	if err != nil {
		t.Skipf("headless windows not supported: %v", err)
	}
	defer w.Release()
	regions = regions[:0]
	var ops op.Ops
	for frame := 0; frame < frames; frame++ {
		build(&ops, frame)
		if err := w.Frame(&ops); err != nil {
			t.Fatal(err)
		}
		got := image.NewRGBA(image.Rectangle{Max: sz})
		if err := w.Screenshot(got); err != nil {
			t.Fatal(err)
		}
		worst := 0
		for i := range got.Pix {
			d := int(math.Abs(float64(got.Pix[i]) - float64(want[frame].Pix[i])))
			worst = max(worst, d)
		}
		// Edges can differ by a few levels when a path lands elsewhere
		// in the coverage atlas, as in the other frame tests.
		if worst > 8 {
			t.Errorf("frame %d differs from the frame drawn whole by %d levels (region %v)", frame, worst, regions[len(regions)-1])
		}
	}
	if len(regions) != frames {
		t.Fatalf("%d frames went through the partial path, want %d", len(regions), frames)
	}
	area := sz.X * sz.Y
	for frame, r := range regions {
		switch {
		case frame == 0:
			if r != (image.Rectangle{Max: sz}) {
				t.Errorf("frame 0 drew %v, want the whole frame", r)
			}
		case frame == 1 || frame == 27 || frame == 28 || frame == 29:
			if !r.Empty() {
				t.Errorf("frame %d changed nothing but drew %v", frame, r)
			}
		default:
			if r.Empty() || r.Dx()*r.Dy() > area/2 {
				t.Errorf("frame %d drew %v for a small change", frame, r)
			}
		}
	}
}
