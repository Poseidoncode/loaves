// SPDX-License-Identifier: Unlicense OR MIT

package app

import (
	"fmt"
	"image"
	"unsafe"

	"github.com/Poseidoncode/loaves/gpu"
	"github.com/Poseidoncode/loaves/internal/d3d11"
	"github.com/Poseidoncode/loaves/internal/env"
)

type d3d11Context struct {
	win *window
	dev *d3d11.Device
	ctx *d3d11.DeviceContext

	swchain       *d3d11.IDXGISwapChain
	renderTarget  *d3d11.RenderTargetView
	width, height int

	// swchain1 is the swap chain's DXGI 1.2 interface, set for a swap
	// chain in the flip model, whose two buffers keep their content.
	swchain1 *d3d11.IDXGISwapChain1
	// presents counts the frames presented since the buffers were
	// made.
	presents int
	// damage is the area of the frame that changed, if damageKnown.
	damage      image.Rectangle
	damageKnown bool
}

// flipSwapChain chooses a swap chain in the flip model, which keeps the
// content of its buffers, so that a frame can draw only what changed.
// LOAVES_D3D11DISCARD=1 chooses the older swap chain, which discards it.
var flipSwapChain = env.Get("D3D11DISCARD") == ""

const debugDirectX = false

func init() {
	drivers = append(drivers, gpuAPI{
		priority: 1,
		initializer: func(w *window) (context, error) {
			hwnd, _, _ := w.HWND()
			var flags uint32
			if debugDirectX {
				flags |= d3d11.CREATE_DEVICE_DEBUG
			}
			dev, ctx, _, err := d3d11.CreateDevice(
				d3d11.DRIVER_TYPE_HARDWARE,
				flags,
			)
			if err != nil {
				return nil, fmt.Errorf("NewContext: %v", err)
			}
			c := &d3d11Context{win: w, dev: dev, ctx: ctx}
			if flipSwapChain {
				// The flip model needs Windows 8; fall back to the
				// older swap chain where it fails.
				if swchain, err := d3d11.CreateFlipSwapChain(dev, hwnd); err == nil {
					sc1, err := d3d11.IUnknownQueryInterface(unsafe.Pointer(swchain), swchain.Vtbl.QueryInterface, &d3d11.IID_IDXGISwapChain1)
					if err == nil {
						c.swchain = swchain
						c.swchain1 = (*d3d11.IDXGISwapChain1)(unsafe.Pointer(sc1))
					} else {
						d3d11.IUnknownRelease(unsafe.Pointer(swchain), swchain.Vtbl.Release)
					}
				}
			}
			if c.swchain == nil {
				swchain, err := d3d11.CreateSwapChain(dev, hwnd)
				if err != nil {
					d3d11.IUnknownRelease(unsafe.Pointer(ctx), ctx.Vtbl.Release)
					d3d11.IUnknownRelease(unsafe.Pointer(dev), dev.Vtbl.Release)
					return nil, err
				}
				c.swchain = swchain
			}
			return c, nil
		},
	})
}

func (c *d3d11Context) API() gpu.API {
	return gpu.Direct3D11{Device: unsafe.Pointer(c.dev)}
}

func (c *d3d11Context) RenderTarget() (gpu.RenderTarget, error) {
	return gpu.Direct3D11RenderTarget{
		RenderTarget: unsafe.Pointer(c.renderTarget),
	}, nil
}

func (c *d3d11Context) Present() error {
	known := c.damageKnown
	c.damageKnown = false
	if c.swchain1 == nil {
		return wrapErr(c.swchain.Present(1, 0))
	}
	var err error
	if known {
		r := c.damage.Intersect(image.Rect(0, 0, c.width, c.height))
		if r.Empty() {
			// Nothing changed. A single pixel says so, where no
			// rectangle at all would mean that everything changed.
			r = image.Rect(0, 0, 1, 1)
		}
		rect := d3d11.RECT{
			Left:   int32(r.Min.X),
			Top:    int32(r.Min.Y),
			Right:  int32(r.Max.X),
			Bottom: int32(r.Max.Y),
		}
		err = c.swchain1.Present1(1, 0, &d3d11.DXGI_PRESENT_PARAMETERS{
			DirtyRectsCount: 1,
			PDirtyRects:     &rect,
		})
	} else {
		err = c.swchain.Present(1, 0)
	}
	if err != nil {
		// The frame may not have reached a buffer as usual.
		c.presents = 0
	} else {
		c.presents++
	}
	return wrapErr(err)
}

// BufferAge returns how many frames ago the content of the buffer the
// next frame draws into was drawn, or 0 when it is unknown. The two
// buffers of a swap chain in the flip model take turns, so a buffer
// holds the frame before the last.
func (c *d3d11Context) BufferAge() int {
	if c.swchain1 == nil || c.presents < 2 {
		return 0
	}
	return 2
}

// SetDamage sets the area of the frame drawn that changed, for the
// next Present.
func (c *d3d11Context) SetDamage(r image.Rectangle, known bool) {
	c.damage, c.damageKnown = r, known
}

func wrapErr(err error) error {
	if err, ok := err.(d3d11.ErrorCode); ok {
		switch err.Code {
		case d3d11.DXGI_STATUS_OCCLUDED:
			// Ignore
			return nil
		case d3d11.DXGI_ERROR_DEVICE_RESET, d3d11.DXGI_ERROR_DEVICE_REMOVED, d3d11.D3DDDIERR_DEVICEREMOVED:
			return gpu.ErrDeviceLost
		}
	}
	return err
}

func (c *d3d11Context) Refresh() error {
	var width, height int
	_, width, height = c.win.HWND()
	if c.renderTarget != nil && width == c.width && height == c.height {
		return nil
	}
	c.releaseFBO()
	if err := c.swchain.ResizeBuffers(0, 0, 0, d3d11.DXGI_FORMAT_UNKNOWN, 0); err != nil {
		return wrapErr(err)
	}
	c.width = width
	c.height = height
	c.presents = 0

	backBuffer, err := c.swchain.GetBuffer(0, &d3d11.IID_Texture2D)
	if err != nil {
		return err
	}
	texture := (*d3d11.Resource)(unsafe.Pointer(backBuffer))
	var renderTarget *d3d11.RenderTargetView
	if c.swchain1 != nil {
		// The flip model's buffers can't store sRGB; draw into them
		// through an sRGB view.
		renderTarget, err = c.dev.CreateRenderTargetViewDesc(texture, &d3d11.RENDER_TARGET_VIEW_DESC{
			Format:        d3d11.DXGI_FORMAT_R8G8B8A8_UNORM_SRGB,
			ViewDimension: d3d11.RTV_DIMENSION_TEXTURE2D,
		})
	} else {
		renderTarget, err = c.dev.CreateRenderTargetView(texture)
	}
	d3d11.IUnknownRelease(unsafe.Pointer(backBuffer), backBuffer.Vtbl.Release)
	if err != nil {
		return err
	}
	c.renderTarget = renderTarget
	return nil
}

func (c *d3d11Context) Lock() error {
	c.ctx.OMSetRenderTargets(c.renderTarget, nil)
	return nil
}

func (c *d3d11Context) Unlock() {}

func (c *d3d11Context) Release() {
	c.releaseFBO()
	if c.swchain1 != nil {
		d3d11.IUnknownRelease(unsafe.Pointer(c.swchain1), c.swchain1.Vtbl.Release)
	}
	if c.swchain != nil {
		d3d11.IUnknownRelease(unsafe.Pointer(c.swchain), c.swchain.Vtbl.Release)
	}
	if c.ctx != nil {
		d3d11.IUnknownRelease(unsafe.Pointer(c.ctx), c.ctx.Vtbl.Release)
	}
	if c.dev != nil {
		d3d11.IUnknownRelease(unsafe.Pointer(c.dev), c.dev.Vtbl.Release)
	}
	*c = d3d11Context{}
	if debugDirectX {
		d3d11.ReportLiveObjects()
	}
}

func (c *d3d11Context) releaseFBO() {
	if c.renderTarget != nil {
		d3d11.IUnknownRelease(unsafe.Pointer(c.renderTarget), c.renderTarget.Vtbl.Release)
		c.renderTarget = nil
	}
}
