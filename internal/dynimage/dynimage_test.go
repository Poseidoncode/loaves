// SPDX-License-Identifier: Unlicense OR MIT

package dynimage

import (
	"image"
	"image/color"
	"testing"
)

// texture mimics a GPU texture kept up to date with Sync.
type texture struct {
	seq     uint64
	pix     *image.RGBA
	uploads []image.Rectangle
}

func (t *texture) sync(d *Image) {
	t.seq = d.Sync(t.seq, func(r image.Rectangle, src *image.RGBA) {
		if t.pix == nil {
			t.pix = image.NewRGBA(src.Rect)
		}
		for y := r.Min.Y; y < r.Max.Y; y++ {
			copy(t.pix.Pix[t.pix.PixOffset(r.Min.X, y):t.pix.PixOffset(r.Max.X, y)], src.Pix[src.PixOffset(r.Min.X, y):])
		}
		t.uploads = append(t.uploads, r)
	})
}

func fill(d *Image, r image.Rectangle, c color.RGBA) {
	d.Edit(r, func(pix *image.RGBA) {
		for y := r.Min.Y; y < r.Max.Y; y++ {
			for x := r.Min.X; x < r.Max.X; x++ {
				pix.SetRGBA(x, y, c)
			}
		}
	})
}

func same(t *testing.T, tex *texture, d *Image) {
	t.Helper()
	for i := range d.pix.Pix {
		if tex.pix.Pix[i] != d.pix.Pix[i] {
			t.Fatalf("texture differs at byte %d", i)
		}
	}
}

func TestSyncUploadsOnlyChanges(t *testing.T) {
	d := New(image.Pt(64, 64))
	var a texture
	a.sync(d)
	if len(a.uploads) != 1 || a.uploads[0] != d.pix.Rect {
		t.Fatalf("first sync must upload everything: %v", a.uploads)
	}
	a.uploads = nil
	a.sync(d)
	if len(a.uploads) != 0 {
		t.Fatal("nothing changed, nothing to upload")
	}
	fill(d, image.Rect(4, 4, 8, 8), color.RGBA{255, 0, 0, 255})
	fill(d, image.Rect(10, 4, 12, 6), color.RGBA{0, 255, 0, 255})
	a.sync(d)
	if len(a.uploads) != 1 || a.uploads[0] != image.Rect(4, 4, 12, 8) {
		t.Fatalf("want one upload of the changed part, got %v", a.uploads)
	}
	same(t, &a, d)
}

func TestSyncTwoTextures(t *testing.T) {
	d := New(image.Pt(32, 32))
	var a, b texture
	a.sync(d)
	b.sync(d)
	fill(d, image.Rect(0, 0, 4, 4), color.RGBA{1, 2, 3, 255})
	a.sync(d) // a moves on; b is behind
	fill(d, image.Rect(20, 20, 24, 24), color.RGBA{4, 5, 6, 255})
	a.sync(d)
	b.sync(d)
	same(t, &a, d)
	same(t, &b, d)
}

func TestManyChangesMerge(t *testing.T) {
	d := New(image.Pt(256, 8))
	var a texture
	a.sync(d)
	for i := 0; i < 100; i++ {
		fill(d, image.Rect(i*2, 0, i*2+1, 1), color.RGBA{uint8(i), 0, 0, 255})
	}
	if len(d.changes) > maxChanges {
		t.Fatalf("%d changes kept", len(d.changes))
	}
	a.sync(d)
	same(t, &a, d)
}
