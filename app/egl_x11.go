// SPDX-License-Identifier: Unlicense OR MIT

//go:build ((linux && !android) || freebsd || openbsd) && !nox11 && !noopengl

package app

import (
	"strings"
	"unsafe"

	"github.com/Poseidoncode/loaves/internal/egl"
	"github.com/Poseidoncode/loaves/internal/gl"
)

type x11Context struct {
	win *x11Window
	*egl.Context
	// software is set when the OpenGL driver draws on the CPU.
	software bool
}

func init() {
	newX11EGLContext = func(w *x11Window) (context, error) {
		disp := egl.NativeDisplayType(unsafe.Pointer(w.display()))
		ctx, err := egl.NewContext(disp)
		if err != nil {
			return nil, err
		}
		win, _, _ := w.window()
		eglSurf := egl.NativeWindowType(uintptr(win))
		if err := ctx.CreateSurface(eglSurf); err != nil {
			ctx.Release()
			return nil, err
		}
		if err := ctx.MakeCurrent(); err != nil {
			ctx.Release()
			return nil, err
		}
		defer ctx.ReleaseCurrent()
		ctx.EnableVSync(true)
		return &x11Context{win: w, Context: ctx, software: softwareGL()}, nil
	}
}

// softwareGL reports whether the current OpenGL context is drawn by one
// of Mesa's software drivers.
func softwareGL() bool {
	f, err := gl.NewFunctions(nil, true)
	if err != nil {
		return false
	}
	r := strings.ToLower(f.GetString(gl.RENDERER))
	return strings.Contains(r, "llvmpipe") || strings.Contains(r, "softpipe") || strings.Contains(r, "swrast")
}

// Software reports whether the window is drawn by a GPU emulated on the
// CPU.
func (c *x11Context) Software() bool {
	return c.software
}

func (c *x11Context) Release() {
	if c.Context != nil {
		c.Context.Release()
		c.Context = nil
	}
}

func (c *x11Context) Refresh() error {
	return nil
}

func (c *x11Context) Lock() error {
	return c.Context.MakeCurrent()
}

func (c *x11Context) Unlock() {
	c.Context.ReleaseCurrent()
}
