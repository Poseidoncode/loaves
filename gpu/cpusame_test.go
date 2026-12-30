// SPDX-License-Identifier: Unlicense OR MIT

package gpu_test

import (
	"bytes"
	"image"
	"image/color"
	"os"
	"testing"

	"github.com/Poseidoncode/loaves/f32"
	"github.com/Poseidoncode/loaves/gpu"
	"github.com/Poseidoncode/loaves/op"
	"github.com/Poseidoncode/loaves/op/clip"
	"github.com/Poseidoncode/loaves/op/paint"
)

// TestCPUSameFrames checks that the CPU renderer skips a frame that is
// the same as the last, and that what it reuses from earlier frames,
// a frame's image and a recorded path's vertices, comes out as a frame
// drawn afresh.
func TestCPUSameFrames(t *testing.T) {
	sz := image.Pt(300, 200)
	pic := image.NewRGBA(image.Rect(0, 0, 8, 8))
	for i := range pic.Pix {
		pic.Pix[i] = uint8(i * 7)
	}
	picOp := paint.NewImageOp(pic)
	pic2 := image.NewRGBA(pic.Rect)
	for i := range pic2.Pix {
		pic2.Pix[i] = uint8(i * 13)
	}
	// A path recorded once and drawn in many frames, as a glyph.
	var glyph op.Ops
	m := op.Record(&glyph)
	var p clip.Path
	p.Begin(&glyph)
	p.MoveTo(f32.Pt(0, 0))
	p.QuadTo(f32.Pt(30, -20), f32.Pt(50, 10))
	p.LineTo(f32.Pt(20, 40))
	p.Close()
	paint.FillShape(&glyph, color.NRGBA{R: 0x20, G: 0x40, B: 0xa0, A: 0xff}, clip.Outline{Path: p.End()}.Op())
	glyphCall := m.Stop()
	type scene struct {
		x     float32
		color uint8
		pic   paint.ImageOp
	}
	draw := func(ops *op.Ops, s scene) {
		// A background over the whole frame becomes its clear.
		paint.Fill(ops, color.NRGBA{R: 0xf0, G: 0xf2, B: 0xf4, A: 0xff})
		paint.FillShape(ops, color.NRGBA{R: s.color, G: 0xe0, B: 0xd0, A: 0xff}, clip.RRect{Rect: image.Rect(10, 10, 140, 90), SE: 9, NW: 9, NE: 9, SW: 9}.Op(ops))
		for i := 0; i < 3; i++ {
			tr := op.Offset(image.Pt(150+i*40, 20+int(s.x)*i)).Push(ops)
			glyphCall.Add(ops)
			tr.Pop()
		}
		tr := op.Affine(f32.AffineId().Scale(f32.Point{}, f32.Pt(4, 4)).Offset(f32.Pt(20, 110))).Push(ops)
		s.pic.Add(ops)
		paint.PaintOp{}.Add(ops)
		tr.Pop()
	}
	fresh := func(s scene) *image.RGBA {
		g, err := gpu.New(gpu.CPU{})
		if err != nil {
			t.Skip(err)
		}
		defer g.Release()
		img := image.NewRGBA(image.Rectangle{Max: sz})
		var ops op.Ops
		draw(&ops, s)
		g.Clear(color.NRGBA{R: 0xff, G: 0xff, B: 0xff, A: 0xff})
		if err := g.Frame(&ops, gpu.CPURenderTarget{Image: img}, sz); err != nil {
			t.Fatal(err)
		}
		return img
	}
	g, err := gpu.New(gpu.CPU{})
	if err != nil {
		t.Skip(err)
	}
	defer g.Release()
	damage := g.(interface {
		Damage() (image.Rectangle, bool)
	})
	img := image.NewRGBA(image.Rectangle{Max: sz})
	var ops op.Ops
	scenes := []struct {
		s     scene
		empty bool
	}{
		{scene{x: 0, color: 0x80, pic: picOp}, false},
		// The same frame, recorded anew.
		{scene{x: 0, color: 0x80, pic: picOp}, true},
		{scene{x: 0, color: 0x80, pic: picOp}, true},
		// A color changes.
		{scene{x: 0, color: 0x90, pic: picOp}, false},
		// The recorded path moves.
		{scene{x: 7, color: 0x90, pic: picOp}, false},
		{scene{x: 7, color: 0x90, pic: picOp}, true},
		// Another image, with the ops' bytes the same.
		{scene{x: 7, color: 0x90, pic: paint.NewImageOp(pic2)}, false},
		{scene{x: 0, color: 0x80, pic: picOp}, false},
	}
	for i, sc := range scenes {
		skipped := gpu.SkippedFrames()
		ops.Reset()
		draw(&ops, sc.s)
		g.Clear(color.NRGBA{R: 0xff, G: 0xff, B: 0xff, A: 0xff})
		if err := g.Frame(&ops, gpu.CPURenderTarget{Image: img}, sz); err != nil {
			t.Fatal(err)
		}
		r, known := damage.Damage()
		if !known {
			t.Fatalf("frame %d: damage not known", i)
		}
		if sc.empty != r.Empty() {
			t.Errorf("frame %d: damage %v, want empty %v", i, r, sc.empty)
		}
		if skip := gpu.SkippedFrames() > skipped; skip != (sc.empty && os.Getenv("LOAVES_NOSAMEFRAME") == "") {
			t.Errorf("frame %d: skipped %v, want %v", i, skip, sc.empty)
		}
		if want := fresh(sc.s); !bytes.Equal(img.Pix, want.Pix) {
			t.Errorf("frame %d: image differs from the frame drawn afresh", i)
		}
	}
}
