// SPDX-License-Identifier: Unlicense OR MIT

package headless

import (
	"image"
	"image/color"
	"testing"

	"github.com/Poseidoncode/loaves/f32"
	"github.com/Poseidoncode/loaves/gpu"
	"github.com/Poseidoncode/loaves/internal/env"
	"github.com/Poseidoncode/loaves/op"
	"github.com/Poseidoncode/loaves/op/clip"
	"github.com/Poseidoncode/loaves/op/paint"
)

// skipCPU skips a test that works with the GPU device directly, when the
// headless windows draw with the CPU renderer.
func skipCPU(t *testing.T) {
	t.Helper()
	if env.Get("HEADLESS_CPU") != "" {
		t.Skip("the test uses the GPU device")
	}
}

// TestCPUBandsMatchOneThread checks that a frame drawn in bands at the
// same time comes out as when drawn by one thread.
func TestCPUBandsMatchOneThread(t *testing.T) {
	t.Setenv("LOAVES_HEADLESS_CPU", "1")
	sz := image.Pt(613, 457)
	pic := image.NewRGBA(image.Rect(0, 0, 64, 48))
	for y := 0; y < 48; y++ {
		for x := 0; x < 64; x++ {
			pic.Set(x, y, color.RGBA{R: uint8(x * 4), G: uint8(y * 5), B: 0x80, A: 0xff})
		}
	}
	draw := func(ops *op.Ops) {
		paint.FillShape(ops, color.NRGBA{R: 0xf4, G: 0xf4, B: 0xf6, A: 0xff}, clip.Rect{Max: sz}.Op())
		for i := 0; i < 30; i++ {
			r := image.Rect(i*17%500, i*29%380, i*17%500+90+i, i*29%380+40+i*2)
			paint.FillShape(ops, color.NRGBA{R: uint8(i * 8), G: 0x60, B: 0xc0, A: uint8(80 + i*5)},
				clip.RRect{Rect: r, SE: 12, NW: 6, NE: 3, SW: 9}.Op(ops))
		}
		st := clip.Ellipse(image.Rect(100, 50, 520, 420)).Push(ops)
		paint.LinearGradientOp{Stop1: f32.Pt(100, 0), Stop2: f32.Pt(520, 0), Color1: color.NRGBA{R: 0xff, A: 0x90}, Color2: color.NRGBA{B: 0xff, A: 0xff}}.Add(ops)
		paint.PaintOp{}.Add(ops)
		st.Pop()
		o := paint.PushOpacity(ops, 0.5)
		tr := op.Affine(f32.AffineId().Scale(f32.Point{}, f32.Pt(3.3, 2.7)).Rotate(f32.Point{}, 0.3).Offset(f32.Pt(220, 40))).Push(ops)
		paint.NewImageOp(pic).Add(ops)
		paint.PaintOp{}.Add(ops)
		tr.Pop()
		o.Pop()
		tr = op.Affine(f32.AffineId().Scale(f32.Point{}, f32.Pt(0.3, 0.3)).Offset(f32.Pt(20, 400))).Push(ops)
		paint.NewImageOp(pic).Add(ops)
		paint.PaintOp{}.Add(ops)
		tr.Pop()
		var p clip.Path
		p.Begin(ops)
		p.MoveTo(f32.Pt(30, 30))
		p.QuadTo(f32.Pt(600, 0), f32.Pt(580, 440))
		p.CubeTo(f32.Pt(300, 200), f32.Pt(200, 500), f32.Pt(30, 30))
		paint.FillShape(ops, color.NRGBA{G: 0x90, A: 0xa0}, clip.Stroke{Path: p.End(), Width: 7}.Op())
	}
	shot := func(threads string) *image.RGBA {
		t.Setenv("LOAVES_CPUTHREADS", threads)
		w, err := NewWindow(sz.X, sz.Y)
		if err != nil {
			t.Skip(err)
		}
		defer w.Release()
		var ops op.Ops
		draw(&ops)
		if err := w.Frame(&ops); err != nil {
			t.Fatal(err)
		}
		img := image.NewRGBA(image.Rectangle{Max: sz})
		if err := w.Screenshot(img); err != nil {
			t.Fatal(err)
		}
		return img
	}
	one, many := shot("1"), shot("5")
	// A band sums the areas of the shapes above it in another order,
	// which may round a level differently.
	n := 0
	for i := range one.Pix {
		d := int(one.Pix[i]) - int(many.Pix[i])
		if d < -1 || d > 1 {
			n++
		}
	}
	if n > 0 {
		t.Errorf("%d bytes differ by more than a level between one thread and bands", n)
	}
}

// TestCPURegionsMatchFresh checks frames where things change far apart,
// which the CPU renderer draws as separate rectangles, against frames
// drawn whole by a new window.
func TestCPURegionsMatchFresh(t *testing.T) {
	t.Setenv("LOAVES_HEADLESS_CPU", "1")
	sz := image.Pt(640, 480)
	draw := func(ops *op.Ops, frame int) {
		paint.FillShape(ops, color.NRGBA{R: 0xf4, G: 0xf4, B: 0xf6, A: 0xff}, clip.Rect{Max: sz}.Op())
		// Still shapes all over.
		for i := 0; i < 24; i++ {
			r := image.Rect(i*26%600, i*41%440, i*26%600+50, i*41%440+30)
			paint.FillShape(ops, color.NRGBA{R: uint8(i * 9), G: 0x70, B: 0xa0, A: 0xc0}, clip.RRect{Rect: r, SE: 8, NW: 8, NE: 8, SW: 8}.Op(ops))
		}
		// Two shapes that move, in opposite corners, one under a
		// translucent layer, and a third that appears now and then.
		dx := frame % 7
		paint.FillShape(ops, color.NRGBA{R: 0xd0, A: 0xff}, clip.Ellipse(image.Rect(20+dx, 20, 80+dx, 70)).Op(ops))
		o := paint.PushOpacity(ops, 0.6)
		paint.FillShape(ops, color.NRGBA{B: 0xd0, A: 0xff}, clip.RRect{Rect: image.Rect(540, 400-dx, 620, 460-dx), SE: 12, NW: 12, NE: 12, SW: 12}.Op(ops))
		o.Pop()
		if frame%3 == 0 {
			paint.FillShape(ops, color.NRGBA{G: 0xb0, A: 0xff}, clip.Rect(image.Rect(560, 30, 600, 60)).Op())
		}
	}
	shot := func(w *Window, frame int) *image.RGBA {
		var ops op.Ops
		draw(&ops, frame)
		if err := w.Frame(&ops); err != nil {
			t.Fatal(err)
		}
		img := image.NewRGBA(image.Rectangle{Max: sz})
		if err := w.Screenshot(img); err != nil {
			t.Fatal(err)
		}
		return img
	}
	w, err := NewWindow(sz.X, sz.Y)
	if err != nil {
		t.Skip(err)
	}
	defer w.Release()
	split := 0
	for frame := 0; frame < 20; frame++ {
		got := shot(w, frame)
		if rs := w.gpu.(interface{ DamageRects() []image.Rectangle }).DamageRects(); len(rs) > 1 {
			split++
		}
		fresh, err := NewWindow(sz.X, sz.Y)
		if err != nil {
			t.Fatal(err)
		}
		want := shot(fresh, frame)
		fresh.Release()
		for i := range got.Pix {
			if d := int(got.Pix[i]) - int(want.Pix[i]); d < -1 || d > 1 {
				t.Fatalf("frame %d differs from a frame drawn whole at byte %d: %d, want %d", frame, i, got.Pix[i], want.Pix[i])
			}
		}
	}
	if split == 0 {
		t.Error("no frame was drawn in separate rectangles")
	}
}

// TestCPUMatchesGPU draws scenes that take the CPU renderer's shortcuts
// with both renderers: stretched pieces of an image that repeat along an
// axis, images drawn at about their size, layers whose ops don't overlap
// and layers whose ops do, and shapes hidden under opaque rectangles.
func TestCPUMatchesGPU(t *testing.T) {
	sz := image.Pt(400, 300)
	// A small image with runs of equal texels along both axes, cut in
	// pieces as a nine-patch is.
	atlas := image.NewRGBA(image.Rect(0, 0, 9, 9))
	for y := 0; y < 9; y++ {
		for x := 0; x < 9; x++ {
			a := uint8(40 + 20*min(x, 8-x) + 10*min(y, 8-y))
			atlas.SetRGBA(x, y, color.RGBA{R: a / 2, G: a / 3, B: a, A: a})
		}
	}
	// Repeat the middle row and column, as the border copies of the
	// nine-patch pieces do.
	for i := 0; i < 9; i++ {
		atlas.SetRGBA(3, i, atlas.RGBAAt(4, i))
		atlas.SetRGBA(5, i, atlas.RGBAAt(4, i))
	}
	for i := 0; i < 9; i++ {
		atlas.SetRGBA(i, 3, atlas.RGBAAt(i, 4))
		atlas.SetRGBA(i, 5, atlas.RGBAAt(i, 4))
	}
	img := paint.NewImageOp(atlas)
	piece := func(ops *op.Ops, src, dst image.Rectangle) {
		sx := float32(dst.Dx()) / float32(src.Dx())
		sy := float32(dst.Dy()) / float32(src.Dy())
		tr := f32.AffineId().Offset(f32.Pt(-float32(src.Min.X), -float32(src.Min.Y))).
			Scale(f32.Point{}, f32.Pt(sx, sy)).
			Offset(f32.Pt(float32(dst.Min.X), float32(dst.Min.Y)))
		cl := clip.Rect(dst).Push(ops)
		st := op.Affine(tr).Push(ops)
		img.Add(ops)
		paint.PaintOp{}.Add(ops)
		st.Pop()
		cl.Pop()
	}
	ninePatch := func(ops *op.Ops, r image.Rectangle) {
		xs := [4]int{r.Min.X, r.Min.X + 4, r.Max.X - 4, r.Max.X}
		ys := [4]int{r.Min.Y, r.Min.Y + 4, r.Max.Y - 4, r.Max.Y}
		cuts := [4]int{0, 4, 5, 9}
		for row := 0; row < 3; row++ {
			for col := 0; col < 3; col++ {
				piece(ops, image.Rect(cuts[col], cuts[row], cuts[col+1], cuts[row+1]),
					image.Rect(xs[col], ys[row], xs[col+1], ys[row+1]))
			}
		}
	}
	draw := func(ops *op.Ops) {
		paint.FillShape(ops, color.NRGBA{R: 0xf0, G: 0xf0, B: 0xf3, A: 0xff}, clip.Rect{Max: sz}.Op())
		// A nine-patch drawn whole, and two under layers whose pieces
		// don't overlap.
		ninePatch(ops, image.Rect(20, 20, 180, 120))
		o := paint.PushOpacity(ops, 0.45)
		ninePatch(ops, image.Rect(210, 30, 380, 140))
		o.Pop()
		o = paint.PushOpacity(ops, 0.7)
		ninePatch(ops, image.Rect(30, 160, 170, 280))
		o.Pop()
		// A layer whose ops overlap.
		o = paint.PushOpacity(ops, 0.5)
		paint.FillShape(ops, color.NRGBA{R: 0xc0, A: 0xff}, clip.Rect(image.Rect(200, 170, 300, 260)).Op())
		paint.FillShape(ops, color.NRGBA{B: 0xc0, A: 0xff}, clip.Ellipse(image.Rect(250, 200, 370, 290)).Op(ops))
		o.Pop()
		// Shapes hidden under opaque rectangles, wholly and in part,
		// and a hidden image.
		paint.FillShape(ops, color.NRGBA{G: 0x90, A: 0x80}, clip.Rect(image.Rect(40, 40, 160, 100)).Op())
		ninePatch(ops, image.Rect(60, 180, 150, 260))
		paint.FillShape(ops, color.NRGBA{R: 0xff, G: 0xff, B: 0xff, A: 0xff}, clip.Rect(image.Rect(30, 30, 170, 110)).Op())
		paint.FillShape(ops, color.NRGBA{R: 0xff, G: 0xff, B: 0xff, A: 0xff}, clip.Rect(image.Rect(50, 170, 160, 200)).Op())
		paint.FillShape(ops, color.NRGBA{R: 0xff, G: 0xff, B: 0xff, A: 0xff}, clip.Rect(image.Rect(50, 200, 160, 270)).Op())
		// A shape under a translucent rectangle shows through.
		paint.FillShape(ops, color.NRGBA{R: 0xe0, A: 0xff}, clip.Rect(image.Rect(320, 160, 390, 200)).Op())
		paint.FillShape(ops, color.NRGBA{R: 0xff, G: 0xff, B: 0xff, A: 0x80}, clip.Rect(image.Rect(310, 150, 395, 210)).Op())
		// Outlines within clips, and clips within outlines, at whole and
		// fractional offsets: rows whose coverage stops in the middle.
		for i, off := range []f32.Point{f32.Pt(180, 205), f32.Pt(290.5, 215.25)} {
			tr := op.Affine(f32.AffineId().Offset(off)).Push(ops)
			rr := clip.RRect{Rect: image.Rect(0, 0, 80, 70), SE: 18, NW: 18, NE: 18, SW: 18}
			ring := clip.Stroke{Path: clip.Ellipse(image.Rect(-10, 10, 70, 90)).Path(ops), Width: 6}.Op()
			var c1, c2 clip.Stack
			if i == 0 {
				c1, c2 = rr.Push(ops), ring.Push(ops)
			} else {
				c1, c2 = ring.Push(ops), rr.Push(ops)
			}
			paint.ColorOp{Color: color.NRGBA{R: 0x20, G: uint8(0x40 + i*0x30), B: 0xd0, A: 0xe0}}.Add(ops)
			paint.PaintOp{}.Add(ops)
			c2.Pop()
			c1.Pop()
			tr.Pop()
		}
	}
	shot := func(cpu bool) *image.RGBA {
		if cpu {
			t.Setenv("LOAVES_HEADLESS_CPU", "1")
		} else {
			t.Setenv("LOAVES_HEADLESS_CPU", "")
		}
		w, err := NewWindow(sz.X, sz.Y)
		if err != nil {
			t.Skip(err)
		}
		defer w.Release()
		var ops op.Ops
		draw(&ops)
		if err := w.Frame(&ops); err != nil {
			t.Fatal(err)
		}
		img := image.NewRGBA(image.Rectangle{Max: sz})
		if err := w.Screenshot(img); err != nil {
			t.Fatal(err)
		}
		return img
	}
	gpu, cpu := shot(false), shot(true)
	bad := 0
	for i := range gpu.Pix {
		if d := int(gpu.Pix[i]) - int(cpu.Pix[i]); d < -3 || d > 3 {
			bad++
		}
	}
	if bad > 0 {
		t.Errorf("%d bytes differ by more than 3 levels between the GPU and the CPU", bad)
	}
}

// TestCPUBGRAMatchesRGBA checks that a frame drawn into an image with
// blue first is the frame drawn as usual with red and blue swapped,
// layers and images included.
func TestCPUBGRAMatchesRGBA(t *testing.T) {
	sz := image.Pt(320, 240)
	pic := image.NewRGBA(image.Rect(0, 0, 16, 12))
	for y := 0; y < 12; y++ {
		for x := 0; x < 16; x++ {
			pic.Set(x, y, color.RGBA{R: uint8(x * 16), G: uint8(y * 20), B: 0x30, A: 0xff})
		}
	}
	draw := func(ops *op.Ops) {
		paint.Fill(ops, color.NRGBA{R: 0xf0, G: 0xe0, B: 0x10, A: 0xff})
		paint.FillShape(ops, color.NRGBA{R: 0xc0, G: 0x20, B: 0x40, A: 0x90}, clip.RRect{Rect: image.Rect(10, 10, 200, 120), SE: 20, NW: 20, NE: 20, SW: 20}.Op(ops))
		st := clip.Rect(image.Rect(150, 60, 310, 200)).Push(ops)
		paint.LinearGradientOp{Stop1: f32.Pt(150, 0), Stop2: f32.Pt(310, 0), Color1: color.NRGBA{R: 0xff, A: 0xff}, Color2: color.NRGBA{B: 0xff, A: 0x80}}.Add(ops)
		paint.PaintOp{}.Add(ops)
		st.Pop()
		// Overlapping shapes keep the layer as an image of its own.
		o := paint.PushOpacity(ops, 0.6)
		paint.FillShape(ops, color.NRGBA{R: 0x20, G: 0xa0, B: 0xf0, A: 0xff}, clip.Ellipse(image.Rect(40, 80, 180, 220)).Op(ops))
		paint.FillShape(ops, color.NRGBA{R: 0xf0, G: 0x80, B: 0x00, A: 0xff}, clip.Rect(image.Rect(100, 100, 260, 230)).Op())
		o.Pop()
		tr := op.Affine(f32.AffineId().Scale(f32.Point{}, f32.Pt(4, 4)).Offset(f32.Pt(220, 20))).Push(ops)
		paint.NewImageOp(pic).Add(ops)
		paint.PaintOp{}.Add(ops)
		tr.Pop()
	}
	shot := func(bgra bool) *image.RGBA {
		g, err := gpu.New(gpu.CPU{})
		if err != nil {
			t.Skip(err)
		}
		defer g.Release()
		img := image.NewRGBA(image.Rectangle{Max: sz})
		var ops op.Ops
		draw(&ops)
		if err := g.Frame(&ops, gpu.CPURenderTarget{Image: img, BGRA: bgra}, sz); err != nil {
			t.Fatal(err)
		}
		return img
	}
	rgba, bgra := shot(false), shot(true)
	n := 0
	for i := 0; i < len(rgba.Pix); i += 4 {
		p, q := rgba.Pix[i:i+4], bgra.Pix[i:i+4]
		if p[0] != q[2] || p[1] != q[1] || p[2] != q[0] || p[3] != q[3] {
			n++
		}
	}
	if n > 0 {
		t.Errorf("%d pixels differ between the RGBA and BGRA frames", n)
	}
}
