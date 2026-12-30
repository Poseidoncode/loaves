// SPDX-License-Identifier: Unlicense OR MIT

package headless

import (
	"fmt"
	"image"
	"image/color"
	"math"
	"testing"
	"time"

	"github.com/Poseidoncode/loaves/font"
	"github.com/Poseidoncode/loaves/font/gofont"
	"github.com/Poseidoncode/loaves/gpu"
	"github.com/Poseidoncode/loaves/layout"
	"github.com/Poseidoncode/loaves/op"
	"github.com/Poseidoncode/loaves/op/clip"
	"github.com/Poseidoncode/loaves/op/paint"
	"github.com/Poseidoncode/loaves/text"
	"github.com/Poseidoncode/loaves/unit"
	"github.com/Poseidoncode/loaves/widget"
)

// TestTextFramesMatchFreshRenderer draws a clock and other text that
// change from frame to frame, with outlines and a stroked border
// recorded anew each frame, the way a program draws a window. The
// renderer keeps the coverage of paths and the vertices of the outlines
// between frames, found by content. Every frame must look like the same
// frame drawn by a new renderer.
func TestTextFramesMatchFreshRenderer(t *testing.T) {
	sz := image.Pt(360, 200)
	shaper := text.NewShaper(text.NoSystemFonts(), text.WithCollection(gofont.Collection()))
	bg := color.NRGBA{R: 0xf6, G: 0xf4, B: 0xf0, A: 0xff}
	build := func(ops *op.Ops, frame int) {
		ops.Reset()
		gtx := layout.Context{
			Ops:         ops,
			Now:         time.Unix(1700000000, 0).Add(time.Duration(frame) * 100 * time.Millisecond),
			Metric:      unit.Metric{PxPerDp: 1.25, PxPerSp: 1.25},
			Constraints: layout.Exact(sz),
		}
		paint.Fill(ops, bg)
		card := image.Rect(20, 20, 340, 180)
		rr := clip.UniformRRect(card, 10)
		paint.FillShape(ops, color.NRGBA{R: 0xff, G: 0xff, B: 0xff, A: 0xff}, rr.Op(ops))
		paint.FillShape(ops, color.NRGBA{R: 0x80, G: 0x80, B: 0x90, A: 0xff},
			clip.Stroke{Path: rr.Path(ops), Width: 1.5}.Op())
		lines := []string{
			fmt.Sprintf("%02d:%02d:%02d.%d", 13, frame/10%60, frame*7%60, frame%10),
			"Hello, world",
			fmt.Sprintf("Count %d of %d", frame*37%1000, 997),
		}
		if frame%5 == 0 {
			lines[1] = "Hello, there"
		}
		for i, s := range lines {
			off := op.Offset(image.Pt(36+i*3, 40+i*40)).Push(ops)
			mat := op.Record(ops)
			paint.ColorOp{Color: color.NRGBA{A: 0xff, B: uint8(60 * i)}}.Add(ops)
			widget.Label{}.Layout(gtx, shaper, font.Font{}, unit.Sp(16+2*i), s, mat.Stop())
			off.Pop()
		}
	}
	frame := func(w *Window, ops *op.Ops) *image.RGBA {
		var err error
		if w.cpu != nil {
			w.gpu.Clear(bg)
			err = w.gpu.Frame(ops, gpu.CPURenderTarget{Image: w.cpu}, w.size)
		} else {
			err = contextDo(w.ctx, func() error {
				w.gpu.Clear(bg)
				w.gpu.(interface{ SetTargetAge(int) }).SetTargetAge(1)
				return w.gpu.Frame(ops, w.fboTex, w.size)
			})
		}
		if err != nil {
			t.Fatal(err)
		}
		img := image.NewRGBA(image.Rectangle{Max: sz})
		if err := w.Screenshot(img); err != nil {
			t.Fatal(err)
		}
		return img
	}
	const frames = 40
	var want []*image.RGBA
	var ops op.Ops
	for i := 0; i < frames; i++ {
		fresh, err := NewWindow(sz.X, sz.Y)
		if err != nil {
			t.Skipf("headless windows not supported: %v", err)
		}
		build(&ops, i)
		want = append(want, frame(fresh, &ops))
		fresh.Release()
	}
	w, err := NewWindow(sz.X, sz.Y)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Release()
	for i := 0; i < frames; i++ {
		build(&ops, i)
		got := frame(w, &ops)
		worst := 0
		for j := range got.Pix {
			worst = max(worst, int(math.Abs(float64(got.Pix[j])-float64(want[i].Pix[j]))))
		}
		if worst > 8 {
			t.Errorf("frame %d differs from a fresh renderer by %d levels", i, worst)
		}
	}
}
