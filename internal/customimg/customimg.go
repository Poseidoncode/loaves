// SPDX-License-Identifier: Unlicense OR MIT

// Package customimg holds the state of a paint.CustomImage: an image that
// program code draws with the window's GPU API.
package customimg

import (
	"image"
	"sync/atomic"
)

// Target is the texture a CustomImage draws into, as the GPU API in use
// sees it. Only the fields of that API are set.
type Target struct {
	// API is "opengl", "direct3d11", "metal" or "vulkan".
	API string
	// Size is the texture's size in pixels.
	Size image.Point
	// FlipY is set when the image's top row is at the bottom of the API's
	// framebuffer coordinates: in OpenGL, clip-space y = -1 is the top of
	// the image.
	FlipY bool
	// Colors written are linear; the texture keeps them as sRGB.

	// OpenGL (and OpenGL ES, WebGL): the window's context is current,
	// GLFramebuffer is bound with GLTexture as its color attachment, and
	// the viewport covers the texture. Gio disables scissor, depth,
	// stencil and face culling afterwards and restores the rest of its
	// state. In WebGL both names are zero; the framebuffer is bound.
	GLFramebuffer, GLTexture uint

	// Direct3D 11: ID3D11Device, ID3D11DeviceContext, and the texture's
	// ID3D11RenderTargetView and ID3D11Texture2D.
	D3D11Device, D3D11Context, D3D11RenderTargetView, D3D11Texture uintptr

	// Metal: id<MTLDevice>, an id<MTLCommandBuffer> with no encoder
	// open (end any encoder you open), and the id<MTLTexture>.
	MetalDevice, MetalCommandBuffer, MetalTexture uintptr

	// Vulkan: VkDevice, a VkCommandBuffer recording outside any render
	// pass, the VkImage in VK_IMAGE_LAYOUT_COLOR_ATTACHMENT_OPTIMAL and
	// its VkImageView and VkFormat. Leave the image in the same layout.
	VulkanDevice, VulkanCommandBuffer uintptr
	VulkanImage, VulkanImageView      uint64
	VulkanFormat                      uint32
}

// Image is the shared state of a custom image.
type Image struct {
	size image.Point
	// rect has the image's bounds and no pixels, for ImageOp.
	rect *image.RGBA
	draw func(Target)
	ver  atomic.Uint64
}

// New returns an image of size that draw paints.
func New(size image.Point, draw func(Target)) *Image {
	m := &Image{size: size, draw: draw, rect: &image.RGBA{Rect: image.Rectangle{Max: size}}}
	m.ver.Store(1)
	return m
}

// Bounds returns an image with the custom image's bounds and no pixels.
func (m *Image) Bounds() *image.RGBA { return m.rect }

// Size returns the image's size.
func (m *Image) Size() image.Point { return m.size }

// Invalidate makes the next frame call draw again.
func (m *Image) Invalidate() { m.ver.Add(1) }

// Version counts calls to Invalidate.
func (m *Image) Version() uint64 { return m.ver.Load() }

// Draw calls the image's draw function.
func (m *Image) Draw(t Target) {
	if m.draw != nil {
		m.draw(t)
	}
}
