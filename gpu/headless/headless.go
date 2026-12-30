// SPDX-License-Identifier: Unlicense OR MIT

// Package headless implements headless windows for rendering
// an operation list to an image.
package headless

import (
	"errors"
	"image"
	"image/color"

	"github.com/Poseidoncode/loaves/gpu"
	"github.com/Poseidoncode/loaves/gpu/internal/driver"
	"github.com/Poseidoncode/loaves/internal/env"
	"github.com/Poseidoncode/loaves/op"
)

// Window is a headless window.
type Window struct {
	size   image.Point
	ctx    context
	dev    driver.Device
	gpu    gpu.GPU
	fboTex driver.Texture
	// cpu is the image of a window drawn with the CPU renderer.
	cpu *image.RGBA
}

type context interface {
	API() gpu.API
	MakeCurrent() error
	ReleaseCurrent()
	Release()
}

var (
	newContextPrimary  func() (context, error)
	newContextFallback func() (context, error)
)

func newContext() (context, error) {
	funcs := []func() (context, error){newContextPrimary, newContextFallback}
	var firstErr error
	for _, f := range funcs {
		if f == nil {
			continue
		}
		c, err := f()
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		return c, nil
	}
	if firstErr != nil {
		return nil, firstErr
	}
	return nil, errors.New("headless: no available GPU backends")
}

// NewWindow creates a new headless window.
//
// With LOAVES_HEADLESS_CPU=1 in the environment, the window draws with the
// CPU renderer instead of a GPU, for testing it.
func NewWindow(width, height int) (*Window, error) {
	if env.Get("HEADLESS_CPU") != "" {
		g, err := gpu.New(gpu.CPU{})
		if err != nil {
			return nil, err
		}
		return &Window{
			size: image.Point{X: width, Y: height},
			gpu:  g,
			cpu:  image.NewRGBA(image.Rect(0, 0, width, height)),
		}, nil
	}
	ctx, err := newContext()
	if err != nil {
		return nil, err
	}
	w := &Window{
		size: image.Point{X: width, Y: height},
		ctx:  ctx,
	}
	err = contextDo(ctx, func() error {
		dev, err := driver.NewDevice(ctx.API())
		if err != nil {
			return err
		}
		fboTex, err := dev.NewTexture(
			driver.TextureFormatSRGBA,
			width, height,
			driver.FilterNearest, driver.FilterNearest,
			driver.BufferBindingFramebuffer,
		)
		if err != nil {
			dev.Release()
			return err
		}
		// Note that the gpu takes ownership of dev.
		gp, err := gpu.NewWithDevice(dev)
		if err != nil {
			fboTex.Release()
			return err
		}
		w.fboTex = fboTex
		w.gpu = gp
		w.dev = dev
		return err
	})
	if err != nil {
		ctx.Release()
		return nil, err
	}
	return w, nil
}

// Release resources associated with the window.
func (w *Window) Release() {
	if w.cpu != nil {
		w.gpu.Release()
		w.gpu = nil
		return
	}
	contextDo(w.ctx, func() error {
		if w.fboTex != nil {
			w.fboTex.Release()
			w.fboTex = nil
		}
		if w.gpu != nil {
			w.gpu.Release()
			w.gpu = nil
		}
		// w.dev is owned and freed by w.gpu.
		w.dev = nil
		return nil
	})
	if w.ctx != nil {
		w.ctx.Release()
		w.ctx = nil
	}
}

// Size returns the window size.
func (w *Window) Size() image.Point {
	return w.size
}

// Frame replaces the window content and state with the
// operation list.
func (w *Window) Frame(frame *op.Ops) error {
	if w.cpu != nil {
		w.gpu.Clear(color.NRGBA{})
		return w.gpu.Frame(frame, gpu.CPURenderTarget{Image: w.cpu}, w.size)
	}
	return contextDo(w.ctx, func() error {
		w.gpu.Clear(color.NRGBA{})
		return w.gpu.Frame(frame, w.fboTex, w.size)
	})
}

// Screenshot transfers the Window content at origin img.Rect.Min to img.
func (w *Window) Screenshot(img *image.RGBA) error {
	if w.cpu != nil {
		r := img.Bounds()
		for y := r.Min.Y; y < r.Max.Y; y++ {
			copy(img.Pix[img.PixOffset(r.Min.X, y):img.PixOffset(r.Max.X, y)], w.cpu.Pix[w.cpu.PixOffset(r.Min.X, y):])
		}
		return nil
	}
	return contextDo(w.ctx, func() error {
		return driver.DownloadImage(w.dev, w.fboTex, img)
	})
}

func contextDo(ctx context, f func() error) error {
	errCh := make(chan error)
	go func() {
		if err := ctx.MakeCurrent(); err != nil {
			errCh <- err
			return
		}
		err := f()
		ctx.ReleaseCurrent()
		errCh <- err
	}()
	return <-errCh
}
