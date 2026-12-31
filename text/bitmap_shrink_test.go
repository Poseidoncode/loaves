// SPDX-License-Identifier: Unlicense OR MIT

package text

import (
	"image"
	"image/color"
	"testing"
)

func TestShrinkBitmap(t *testing.T) {
	big := image.NewRGBA(image.Rect(0, 0, 160, 160))
	// A checkerboard of single pixels: sampled without a filter it comes
	// out black or white; averaged it comes out grey.
	for y := range 160 {
		for x := range 160 {
			if (x+y)%2 == 0 {
				big.Set(x, y, color.White)
			} else {
				big.Set(x, y, color.Black)
			}
		}
	}
	got := shrinkBitmap(big, image.Pt(20, 20))
	if sz := got.Bounds().Size(); sz != image.Pt(20, 20) {
		t.Fatalf("size %v, want 20x20", sz)
	}
	r, _, _, _ := got.At(10, 10).RGBA()
	if v := r >> 8; v < 96 || v > 160 {
		t.Errorf("middle pixel %d: not averaged to grey", v)
	}
	// A bitmap near the target size is left for the GPU to scale.
	near := image.NewRGBA(image.Rect(0, 0, 28, 28))
	if shrinkBitmap(near, image.Pt(20, 20)) != image.Image(near) {
		t.Error("a bitmap under 1.5 times the target was rescaled")
	}
	// No target size, no change.
	if shrinkBitmap(big, image.Point{}) != image.Image(big) {
		t.Error("changed with an empty target")
	}
}
