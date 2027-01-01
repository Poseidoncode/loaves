// SPDX-License-Identifier: Unlicense OR MIT

package gpu

import (
	"image"
	"math"
	"testing"

	"github.com/Poseidoncode/loaves/internal/f32color"
)

// TestSampleExtremes checks that texture coordinates, and steps between
// them, that are beyond numbers don't make the CPU renderer index
// outside the image. What a float32 becomes as an int when it doesn't
// fit differs between processors.
func TestSampleExtremes(t *testing.T) {
	src := image.NewRGBA(image.Rect(0, 0, 8, 8))
	for i := range src.Pix {
		src.Pix[i] = 0xff
	}
	inf, nan := float32(math.Inf(1)), float32(math.NaN())
	vals := []float32{0, .5, 1e10, -1e10, 1e30, -1e30, inf, -inf, nan}
	for _, filter := range []byte{filterLinear, filterNearest} {
		for _, step := range []float32{1, 1e10, 1e30, inf, nan} {
			ut := uvMapper{clip: image.Rect(0, 0, 4, 4), dux: step, dvy: step}
			s := newSampler(new(mipCache), src, filter, ut)
			s.constantAxes(ut, ut.clip)
			for _, u := range vals {
				for _, v := range vals {
					p := [4]byte{1, 2, 3, 4}
					blendPixel(p[:], s.sample(u, v), 1)
				}
			}
		}
	}
}

// TestBlendNaN checks that a color that isn't a number blends to some
// pixel.
func TestBlendNaN(t *testing.T) {
	nan := float32(math.NaN())
	p := [4]byte{1, 2, 3, 4}
	blendPixel(p[:], f32color.RGBA{R: nan, G: nan, B: nan, A: nan}, 1)
	if p != [4]byte{} {
		t.Errorf("NaN blends to %v, want nothing", p)
	}
}
