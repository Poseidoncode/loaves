// SPDX-License-Identifier: Unlicense OR MIT

//go:build linux && cgo

package headless

import (
	"image"
	"image/color"
	"testing"

	"github.com/Poseidoncode/loaves/internal/gl"
	"github.com/Poseidoncode/loaves/op"
	"github.com/Poseidoncode/loaves/op/paint"
)

// A CustomImage is drawn by the program with the GPU API (here OpenGL,
// or Vulkan when EGL is missing), again after Invalidate, and Gio's own
// drawing goes on unharmed.
func TestCustomImage(t *testing.T) {
	w, release := newTestWindow(t)
	defer release()
	f, err := gl.NewFunctions(nil, false)
	if err != nil {
		t.Skip(err)
	}
	calls := 0
	var target paint.CustomTarget
	shade := [3]float32{1, 0, 0}
	img := paint.NewCustomImage(image.Pt(64, 64), func(tg paint.CustomTarget) {
		calls++
		target = tg
		if tg.API != "opengl" {
			return
		}
		f.ClearColor(shade[0], shade[1], shade[2], 1)
		f.Clear(gl.COLOR_BUFFER_BIT)
		// The top-left quarter, which in OpenGL is the bottom rows.
		f.Enable(gl.SCISSOR_TEST)
		f.Scissor(0, 0, 32, 32)
		f.ClearColor(0, 0, 1, 1)
		f.Clear(gl.COLOR_BUFFER_BIT)
	})
	frame := func() *image.RGBA {
		t.Helper()
		var ops op.Ops
		paint.Fill(&ops, color.NRGBA{G: 0xff, A: 0xff})
		img.Op().Add(&ops)
		paint.PaintOp{}.Add(&ops)
		if err := w.Frame(&ops); err != nil {
			t.Fatal(err)
		}
		out := image.NewRGBA(image.Rectangle{Max: w.Size()})
		if err := w.Screenshot(out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	shot := frame()
	t.Logf("drawn with %s", target.API)
	check := func(x, y int, want color.RGBA) {
		t.Helper()
		if got := shot.RGBAAt(x, y); got != want {
			t.Errorf("(%d, %d) = %v, want %v", x, y, got, want)
		}
	}
	blue, red, green := color.RGBA{0, 0, 0xff, 0xff}, color.RGBA{0xff, 0, 0, 0xff}, color.RGBA{0, 0xff, 0, 0xff}
	if target.API == "vulkan" {
		// The program recorded nothing: the image stays transparent and
		// Gio's fill shows through.
		check(10, 10, green)
		check(100, 100, green)
		if target.VulkanDevice == 0 || target.VulkanCommandBuffer == 0 || target.VulkanImage == 0 || target.VulkanImageView == 0 {
			t.Errorf("target %+v", target)
		}
		return
	}
	if target.API != "opengl" {
		t.Skipf("custom drawing tested with OpenGL and Vulkan only; this is %q", target.API)
	}
	check(10, 10, blue)
	check(50, 50, red)
	check(100, 100, green) // Gio's own fill around the image
	if target.Size != image.Pt(64, 64) || !target.FlipY || target.GLFramebuffer == 0 {
		t.Errorf("target %+v", target)
	}
	frame()
	if calls != 1 {
		t.Errorf("drawn %d times without Invalidate", calls)
	}
	shade = [3]float32{1, 1, 0}
	img.Invalidate()
	shot = frame()
	check(50, 50, color.RGBA{0xff, 0xff, 0, 0xff})
	check(100, 100, green)
	if calls != 2 {
		t.Errorf("drawn %d times, want 2", calls)
	}
}
