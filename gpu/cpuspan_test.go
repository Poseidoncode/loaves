// SPDX-License-Identifier: Unlicense OR MIT

package gpu

import (
	"image"
	"math/rand"
	"testing"

	"github.com/Poseidoncode/loaves/f32"
)

// denseMask is a mask's coverage at every pixel, read through its spans.
func denseMask(m *coverMask) []float32 {
	w := m.r.Dx()
	out := make([]float32, w*m.r.Dy())
	for y, s := range m.spans {
		for x := s.lo; x < s.hi; x++ {
			out[y*w+int(x)] = m.at(y, x)
		}
	}
	return out
}

// randomRow makes a row with runs of nothing, full and partial coverage.
func randomRow(rnd *rand.Rand, row []float32) {
	for x := 0; x < len(row); {
		n := 1 + rnd.Intn(6)
		v := float32(0)
		switch rnd.Intn(3) {
		case 1:
			v = 1
		case 2:
			v = rnd.Float32()
		}
		for ; n > 0 && x < len(row); n-- {
			row[x] = v
			if v > 0 && v < 1 {
				row[x] = rnd.Float32()
			}
			x++
		}
	}
}

// TestCoverSpans checks that masks read through their spans, kept as
// bytes and moved, and multiplied by others, give the coverage of each
// pixel as computed without spans.
func TestCoverSpans(t *testing.T) {
	rnd := rand.New(rand.NewSource(1))
	r := image.Rect(3, 5, 40, 30)
	w, h := r.Dx(), r.Dy()
	for iter := 0; iter < 300; iter++ {
		var a, b coverMask
		a.resize(r)
		b.resize(r)
		va := make([]float32, w*h)
		vb := make([]float32, w*h)
		for y := 0; y < h; y++ {
			randomRow(rnd, va[y*w:y*w+w])
			randomRow(rnd, vb[y*w:y*w+w])
		}
		copy(a.cov, va)
		copy(b.cov, vb)
		for y := 0; y < h; y++ {
			a.spans[y] = rowSpan(a.cov[y*w : y*w+w])
			b.spans[y] = rowSpan(b.cov[y*w : y*w+w])
		}
		da := denseMask(&a)
		for i := range va {
			if da[i] != va[i] {
				t.Fatalf("iteration %d: pixel %d reads %v through its span, not %v", iter, i, da[i], va[i])
			}
		}
		a.mul(&b)
		prod := denseMask(&a)
		for i := range va {
			if want := va[i] * vb[i]; prod[i] != want {
				t.Fatalf("iteration %d: pixel %d of the product is %v, not %v", iter, i, prod[i], want)
			}
		}
		// A kept mask, as bytes, moved by an offset into another area.
		e := &cpuCover{rect: image.Rect(-2, -3, w-2, h-3), cov: make([]uint8, w*h)}
		for i, v := range vb {
			e.cov[i] = uint8(v*255 + 0.5)
		}
		e.spans = make([]span, h)
		for y := range e.spans {
			e.spans[y] = rowSpanBytes(e.cov[y*w : y*w+w])
		}
		off := f32.Pt(float32(rnd.Intn(11)-5), float32(rnd.Intn(11)-5))
		var c coverMask
		c.copyFrom(r, e, off)
		dc := denseMask(&c)
		ox, oy := int(off.X)+e.rect.Min.X-r.Min.X, int(off.Y)+e.rect.Min.Y-r.Min.Y
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				var want float32
				if ex, ey := x-ox, y-oy; ex >= 0 && ex < w && ey >= 0 && ey < h {
					want = coverageLevels[e.cov[ey*w+ex]]
				}
				if got := dc[y*w+x]; got != want {
					t.Fatalf("iteration %d: kept mask at %v reads %v at (%d, %d), not %v", iter, off, got, x, y, want)
				}
			}
		}
	}
}
