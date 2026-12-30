// SPDX-License-Identifier: Unlicense OR MIT

// Package dynimage holds the pixels of a paint.DynamicImage and the
// record of which parts changed, so the GPU renderer can update its
// texture in place instead of uploading the whole image again.
package dynimage

import (
	"image"
	"sync"
)

// maxChanges is the most changed rectangles kept; beyond it the oldest
// are merged.
const maxChanges = 32

// Image is the shared state of a dynamic image. The program edits it
// and the renderer reads it, possibly from another goroutine.
type Image struct {
	mu  sync.Mutex
	pix *image.RGBA
	// seq counts edits. Changes after a texture's seq are what it lacks.
	seq uint64
	// base is the seq up to which changes were dropped: a texture older
	// than base needs the whole image.
	base    uint64
	changes []change
}

type change struct {
	seq uint64
	r   image.Rectangle
}

// New returns a transparent image of the given size.
func New(size image.Point) *Image {
	return &Image{pix: image.NewRGBA(image.Rectangle{Max: size}), seq: 1, base: 1}
}

// Pixels returns the image the renderer reads. Its bounds never change;
// its pixels may only be read through Sync.
func (d *Image) Pixels() *image.RGBA { return d.pix }

// Edit calls f with the pixels; f may change the pixels inside r only.
func (d *Image) Edit(r image.Rectangle, f func(pix *image.RGBA)) {
	r = r.Intersect(d.pix.Rect)
	d.mu.Lock()
	defer d.mu.Unlock()
	f(d.pix)
	if r.Empty() {
		return
	}
	d.seq++
	if n := len(d.changes); n > 0 && d.changes[n-1].seq == d.seq-1 && d.changes[n-1].r.Union(r).Size() == d.changes[n-1].r.Size() {
		// Inside the last change: only its seq moves.
		d.changes[n-1] = change{d.seq, d.changes[n-1].r}
		return
	}
	if len(d.changes) == maxChanges {
		// Merge the two oldest. A texture that has the first but not
		// the second gets both again, which is harmless.
		d.changes[1].r = d.changes[1].r.Union(d.changes[0].r)
		d.changes = append(d.changes[:0], d.changes[1:]...)
	}
	d.changes = append(d.changes, change{d.seq, r})
}

// Sync brings a texture made at seq since up to date: it calls upload
// with the part of the image that changed after since, or with the whole
// image when since is 0 or too old. upload runs with the image locked
// and must not keep src. Sync returns the seq the texture now has.
func (d *Image) Sync(since uint64, upload func(r image.Rectangle, src *image.RGBA)) uint64 {
	d.mu.Lock()
	defer d.mu.Unlock()
	if since == d.seq {
		return since
	}
	if since == 0 || since < d.base {
		upload(d.pix.Rect, d.pix)
		d.forget(since)
		return d.seq
	}
	var r image.Rectangle
	for _, c := range d.changes {
		if c.seq > since {
			r = r.Union(c.r)
		}
	}
	if !r.Empty() {
		upload(r, d.pix)
	}
	d.forget(since)
	return d.seq
}

// forget drops the changes that the texture just synced from since had
// already: a texture still older than them uploads the whole image.
func (d *Image) forget(since uint64) {
	i := 0
	for i < len(d.changes) && d.changes[i].seq <= since {
		i++
	}
	if i > 0 {
		d.base = max(d.base, d.changes[i-1].seq)
		d.changes = append(d.changes[:0], d.changes[i:]...)
	}
}
