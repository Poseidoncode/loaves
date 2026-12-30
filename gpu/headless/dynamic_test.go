// SPDX-License-Identifier: Unlicense OR MIT

package headless

import (
	"image"
	"image/color"
	"testing"

	"github.com/Poseidoncode/loaves/op"
	"github.com/Poseidoncode/loaves/op/paint"
)

// A DynamicImage shows each edit in the next frame, small images too
// (which would otherwise go to the image atlas).
func TestDynamicImage(t *testing.T) {
	for _, size := range []int{64, 256} {
		w, release := newTestWindow(t)
		d := paint.NewDynamicImage(image.Pt(size, size))
		fill := func(r image.Rectangle, c color.RGBA) {
			d.Edit(r, func(pix *image.RGBA) {
				for y := r.Min.Y; y < r.Max.Y; y++ {
					for x := r.Min.X; x < r.Max.X; x++ {
						pix.SetRGBA(x, y, c)
					}
				}
			})
		}
		frame := func() *image.RGBA {
			t.Helper()
			var ops op.Ops
			paint.ColorOp{Color: color.NRGBA{A: 0xff}}.Add(&ops)
			paint.PaintOp{}.Add(&ops)
			im := d.Op()
			im.Filter = paint.FilterNearest
			if size == 64 {
				im.Filter = paint.FilterLinear
			}
			im.Add(&ops)
			paint.PaintOp{}.Add(&ops)
			if err := w.Frame(&ops); err != nil {
				t.Fatal(err)
			}
			img := image.NewRGBA(image.Rectangle{Max: w.Size()})
			if err := w.Screenshot(img); err != nil {
				t.Fatal(err)
			}
			return img
		}
		red := color.RGBA{0xff, 0, 0, 0xff}
		blue := color.RGBA{0, 0, 0xff, 0xff}
		fill(image.Rect(0, 0, size, size), red)
		img := frame()
		if got := img.RGBAAt(size/2, size/2); got != red {
			t.Errorf("size %d: first frame shows %v, want red", size, got)
		}
		fill(image.Rect(8, 8, 24, 24), blue)
		img = frame()
		if got := img.RGBAAt(16, 16); got != blue {
			t.Errorf("size %d: edited part shows %v, want blue", size, got)
		}
		if got := img.RGBAAt(size-4, size-4); got != red {
			t.Errorf("size %d: unedited part shows %v, want red", size, got)
		}
		// Not drawn for a frame: the texture is freed and made again.
		var empty op.Ops
		if err := w.Frame(&empty); err != nil {
			t.Fatal(err)
		}
		fill(image.Rect(size-8, size-8, size, size), blue)
		img = frame()
		if got, got2 := img.RGBAAt(16, 16), img.RGBAAt(size-4, size-4); got != blue || got2 != blue {
			t.Errorf("size %d: after a frame away, shows %v and %v, want blue", size, got, got2)
		}
		release()
	}
}

// BenchmarkTileEdit compares a 24-pixel dab on each of 40 tiles of 258
// pixels, sent as new ImageOps, with the same dabs in DynamicImages.
func BenchmarkTileEdit(b *testing.B) {
	const tiles, size = 40, 258
	dab := image.Rect(100, 100, 124, 124)
	for _, dynamic := range []bool{false, true} {
		name := "ImageOp"
		if dynamic {
			name = "DynamicImage"
		}
		b.Run(name, func(b *testing.B) {
			w, err := NewWindow(1600, 1000)
			if err != nil {
				b.Skip(err)
			}
			defer w.Release()
			rgba := make([]*image.RGBA, tiles)
			dyn := make([]paint.DynamicImage, tiles)
			for i := range rgba {
				rgba[i] = image.NewRGBA(image.Rect(0, 0, size, size))
				dyn[i] = paint.NewDynamicImage(image.Pt(size, size))
			}
			var ops op.Ops
			b.ResetTimer()
			for n := 0; n < b.N; n++ {
				ops.Reset()
				c := color.RGBA{uint8(n), 0x80, 0, 0xff}
				for i := 0; i < tiles; i++ {
					var im paint.ImageOp
					if dynamic {
						dyn[i].Edit(dab, func(pix *image.RGBA) {
							for y := dab.Min.Y; y < dab.Max.Y; y++ {
								for x := dab.Min.X; x < dab.Max.X; x++ {
									pix.SetRGBA(x, y, c)
								}
							}
						})
						im = dyn[i].Op()
					} else {
						// What the canvas does today: copy and send anew.
						fresh := image.NewRGBA(rgba[i].Rect)
						copy(fresh.Pix, rgba[i].Pix)
						for y := dab.Min.Y; y < dab.Max.Y; y++ {
							for x := dab.Min.X; x < dab.Max.X; x++ {
								fresh.SetRGBA(x, y, c)
							}
						}
						rgba[i] = fresh
						im = paint.NewImageOp(fresh)
					}
					st := op.Offset(image.Pt(i%8*size, i/8*size)).Push(&ops)
					im.Add(&ops)
					paint.PaintOp{}.Add(&ops)
					st.Pop()
				}
				if err := w.Frame(&ops); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
