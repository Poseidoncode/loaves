// SPDX-License-Identifier: Unlicense OR MIT

package paint

import (
	"image"

	"github.com/Poseidoncode/loaves/internal/dynimage"
)

// DynamicImage is an image whose pixels change in place. Where an ImageOp
// must be made again after every change, and the GPU renderer then makes
// a new texture and uploads the whole image, a DynamicImage keeps its
// texture and uploads only the parts changed since the last frame. It
// suits images that change a little at a time, such as tiles of a
// canvas being painted.
//
// Edit may be called from any goroutine. A DynamicImage may be drawn in
// several windows; a window that missed many changes uploads it whole.
// Images larger than the GPU's largest texture are scaled down and
// uploaded whole after every change.
//
// DynamicImage is part of Fish's Gio fork.
type DynamicImage struct {
	d *dynimage.Image
}

// NewDynamicImage returns a transparent image of the given size.
func NewDynamicImage(size image.Point) DynamicImage {
	return DynamicImage{d: dynimage.New(size)}
}

// Size returns the size of the image.
func (d DynamicImage) Size() image.Point {
	if d.d == nil {
		return image.Point{}
	}
	return d.d.Pixels().Rect.Size()
}

// Edit calls f with the image's pixels. f may change pixels inside r only;
// r is what the next frame uploads. f must not keep pix.
func (d DynamicImage) Edit(r image.Rectangle, f func(pix *image.RGBA)) {
	d.d.Edit(r, f)
}

// Op returns an ImageOp that draws the image as it is when the frame is
// rendered.
func (d DynamicImage) Op() ImageOp {
	if d.d == nil {
		return ImageOp{}
	}
	return ImageOp{src: d.d.Pixels(), handle: d.d}
}
