// SPDX-License-Identifier: Unlicense OR MIT

package headless

import (
	"fmt"
	"image"
	"image/color"
	"math"
	"testing"

	"github.com/Poseidoncode/loaves/gpu/internal/driver"
	"github.com/Poseidoncode/loaves/op"
	"github.com/Poseidoncode/loaves/op/clip"
	"github.com/Poseidoncode/loaves/op/paint"
)

// TestPartialFramesClearColor draws frames whose background comes only
// from the clear color, as in a program window, with translucent shapes
// that move, change and go away. The target doesn't keep a frame the
// renderer can tell of, so the renderer draws the changed parts into a
// texture of its own that it copies to the target. Every frame must
// look like the same frame drawn whole by a new renderer.
func TestPartialFramesClearColor(t *testing.T) {
	t.Setenv("LOAVES_PARTIALCOPY", "1")
	testPartialFramesClearColor(t, false, 0)
}

// TestPartialFramesBufferAge is TestPartialFramesClearColor with
// targets that hold the frame drawn one, two or three frames before,
// like window buffers that tell their age, so that the change is drawn
// into the target.
func TestPartialFramesBufferAge(t *testing.T) {
	for _, n := range []int{1, 2, 3} {
		t.Run(fmt.Sprintf("age%d", n), func(t *testing.T) {
			testPartialFramesClearColor(t, false, n)
		})
	}
	// A target whose age is sometimes unknown, so that the renderer
	// switches between drawing into it and drawing through its own
	// texture.
	t.Run("sometimes", func(t *testing.T) {
		t.Setenv("LOAVES_PARTIALCOPY", "1")
		testPartialFramesClearColor(t, false, -1)
	})
}

// TestPartialFramesWindowBuffer is TestPartialFramesClearColor with a
// target that, like most windows, doesn't store sRGB, so that an OpenGL
// ES backend draws into a buffer of its own that keeps the last frame,
// and the change is drawn there.
func TestPartialFramesWindowBuffer(t *testing.T) {
	testPartialFramesClearColor(t, true, 0)
}

// testPartialFramesClearColor draws the frames into a window with
// buffers targets that are used in turn, or into its target texture
// for buffers 0. For buffers -1, it uses one target whose age it tells
// on some frames only. With linear, the targets don't store sRGB.
func testPartialFramesClearColor(t *testing.T, linear bool, buffers int) {
	skipCPU(t)
	sz := image.Pt(320, 200)
	newWindow := func() (*Window, error) {
		w, err := NewWindow(sz.X, sz.Y)
		if err != nil || !linear {
			return w, err
		}
		err = contextDo(w.ctx, func() error {
			tex, err := w.dev.NewTexture(driver.TextureFormatRGBA8, sz.X, sz.Y,
				driver.FilterNearest, driver.FilterNearest, driver.BufferBindingFramebuffer)
			if err != nil {
				return err
			}
			w.fboTex.Release()
			w.fboTex = tex
			return nil
		})
		if err != nil {
			w.Release()
		}
		return w, err
	}
	bg := color.NRGBA{R: 0xf4, G: 0xf0, B: 0xe8, A: 0xff}
	build := func(ops *op.Ops, frame int) {
		ops.Reset()
		for i := 0; i < 6; i++ {
			r := image.Rect(10+i*50, 10, 50+i*50, 50)
			paint.FillShape(ops, color.NRGBA{R: uint8(40 * i), G: 0x60, B: 0xc0, A: 0x90}, clip.UniformRRect(r, 8).Op(ops))
		}
		x := 10 + (frame%10)*20
		paint.FillShape(ops, color.NRGBA{R: 0xe0, G: 0x30, A: 0x70}, clip.Ellipse(image.Rect(x, 80, x+40, 120)).Op(ops))
		if frame%3 == 0 {
			paint.FillShape(ops, color.NRGBA{B: 0xff, A: 0x60}, clip.Rect(image.Rect(100, 140, 180, 190)).Op())
		}
		if frame%4 < 2 {
			paint.FillShape(ops, color.NRGBA{G: 0x90, A: 0xff}, clip.Ellipse(image.Rect(250, 130, 290, 170)).Op(ops))
		}
	}
	// targets holds the window's buffers, and drawn counts the frames
	// drawn into the window.
	var targets []driver.Texture
	drawn := 0
	frame := func(w *Window, ops *op.Ops, ages bool) *image.RGBA {
		target := w.fboTex
		age := 0
		if ages {
			target = targets[drawn%len(targets)]
			if drawn >= len(targets) {
				age = len(targets)
			}
			if buffers < 0 && drawn%5 >= 3 {
				age = 0
			}
			drawn++
		}
		err := contextDo(w.ctx, func() error {
			w.gpu.Clear(bg)
			if ages {
				w.gpu.(interface{ SetTargetAge(int) }).SetTargetAge(age)
			}
			return w.gpu.Frame(ops, target, w.size)
		})
		if err != nil {
			t.Fatal(err)
		}
		img := image.NewRGBA(image.Rectangle{Max: sz})
		err = contextDo(w.ctx, func() error {
			return driver.DownloadImage(w.dev, target, img)
		})
		if err != nil {
			t.Fatal(err)
		}
		return img
	}
	const frames = 24
	var want []*image.RGBA
	var ops op.Ops
	for i := 0; i < frames; i++ {
		fresh, err := newWindow()
		if err != nil {
			t.Skipf("headless windows not supported: %v", err)
		}
		build(&ops, i)
		want = append(want, frame(fresh, &ops, false))
		fresh.Release()
	}
	w, err := newWindow()
	if err != nil {
		t.Fatal(err)
	}
	defer w.Release()
	if buffers != 0 {
		err := contextDo(w.ctx, func() error {
			for range max(buffers, 1) {
				tex, err := w.dev.NewTexture(driver.TextureFormatSRGBA, sz.X, sz.Y,
					driver.FilterNearest, driver.FilterNearest, driver.BufferBindingFramebuffer)
				if err != nil {
					return err
				}
				targets = append(targets, tex)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		defer contextDo(w.ctx, func() error {
			for _, tex := range targets {
				tex.Release()
			}
			return nil
		})
	}
	for i := 0; i < frames; i++ {
		build(&ops, i)
		got := frame(w, &ops, buffers != 0)
		worst := 0
		for j := range got.Pix {
			worst = max(worst, int(math.Abs(float64(got.Pix[j])-float64(want[i].Pix[j]))))
		}
		if worst > 8 {
			t.Errorf("frame %d differs from a fresh renderer by %d levels", i, worst)
		}
	}
}
