// SPDX-License-Identifier: Unlicense OR MIT

package paint

import (
	"image"

	"github.com/Poseidoncode/loaves/internal/customimg"
)

// CustomImage is an image that program code draws itself, with the
// window's GPU API, into a texture that Gio then draws like any other
// image. It is the way out when drawing on the CPU is too slow: a live
// filter, a blur or a blend of many layers can run as shaders of the
// program's own.
//
// Gio calls the draw function during rendering, on the goroutine that
// renders, when the image is first drawn and in the first frame after
// each Invalidate. The function receives the texture as the API in use
// sees it (CustomTarget): an OpenGL framebuffer with the context current,
// a Direct3D 11 render target view, a Metal texture and command buffer,
// or a Vulkan image and command buffer. It must use only the fields of
// that API, finish before returning, and keep none of them.
//
// The texture is freed when a frame doesn't draw the image, and the next
// frame that draws it calls the function again.
//
// CustomImage is part of Fish's Gio fork.
type CustomImage struct {
	m *customimg.Image
}

// CustomTarget is the texture a CustomImage draws into.
type CustomTarget = customimg.Target

// NewCustomImage returns an image of size that draw paints.
func NewCustomImage(size image.Point, draw func(t CustomTarget)) CustomImage {
	return CustomImage{m: customimg.New(size, draw)}
}

// Size returns the image's size.
func (c CustomImage) Size() image.Point {
	if c.m == nil {
		return image.Point{}
	}
	return c.m.Size()
}

// Invalidate makes the next frame that draws the image call its draw
// function again. It may be called from any goroutine.
func (c CustomImage) Invalidate() { c.m.Invalidate() }

// Op returns an ImageOp that draws the image.
func (c CustomImage) Op() ImageOp {
	if c.m == nil {
		return ImageOp{}
	}
	// src only carries the size; the pixels are on the GPU.
	return ImageOp{src: c.m.Bounds(), handle: c.m}
}
