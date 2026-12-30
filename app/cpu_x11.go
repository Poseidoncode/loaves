// SPDX-License-Identifier: Unlicense OR MIT

//go:build ((linux && !android) || freebsd || openbsd) && !nox11

package app

/*
#cgo freebsd openbsd CFLAGS: -I/usr/X11R6/include -I/usr/local/include
#cgo freebsd openbsd LDFLAGS: -L/usr/X11R6/lib -L/usr/local/lib -lX11 -lXext
#cgo linux pkg-config: x11 xext

#include <stdlib.h>
#include <sys/ipc.h>
#include <sys/shm.h>
#include <X11/Xlib.h>
#include <X11/Xutil.h>
#include <X11/extensions/XShm.h>

// gio_putCPUImage sends the w by h pixels at (x, y) of the iw by ih
// image at data, whose rows are stride bytes apart, to (x, y) in win.
static int gio_putCPUImage(Display *d, Window win, GC gc, Visual *v, int depth, char *data, int iw, int ih, int stride, int x, int y, int w, int h) {
	XImage *img = XCreateImage(d, v, depth, ZPixmap, 0, data, iw, ih, 32, stride);
	if (img == NULL) {
		return 0;
	}
	// The pixels are blue, green, red and alpha bytes: 32-bit words
	// with the least significant byte first.
	img->byte_order = LSBFirst;
	XPutImage(d, win, gc, img, x, y, x, y, w, h);
	// The pixels belong to the caller.
	img->data = NULL;
	XDestroyImage(img);
	XFlush(d);
	return 1;
}

static int gio_shmFailed;

static int gio_shmError(Display *d, XErrorEvent *e) {
	gio_shmFailed = 1;
	return 0;
}

// gio_shmCreate makes a w by h image whose pixels the server reads
// from memory it shares with the program, or returns NULL where it
// can't, as when the server runs on another machine.
static XImage *gio_shmCreate(Display *d, Visual *v, int depth, int w, int h, XShmSegmentInfo *info) {
	if (!XShmQueryExtension(d) || ImageByteOrder(d) != LSBFirst) {
		return NULL;
	}
	XImage *img = XShmCreateImage(d, v, depth, ZPixmap, NULL, info, w, h);
	if (img == NULL) {
		return NULL;
	}
	if (img->bits_per_pixel != 32 || img->bytes_per_line != w*4) {
		XDestroyImage(img);
		return NULL;
	}
	info->shmid = shmget(IPC_PRIVATE, (size_t)img->bytes_per_line*h, IPC_CREAT|0600);
	if (info->shmid < 0) {
		XDestroyImage(img);
		return NULL;
	}
	info->shmaddr = shmat(info->shmid, NULL, 0);
	if (info->shmaddr == (char *)-1) {
		shmctl(info->shmid, IPC_RMID, NULL);
		XDestroyImage(img);
		return NULL;
	}
	img->data = info->shmaddr;
	info->readOnly = True;
	// A server that can't reach the memory refuses it with an error,
	// which mustn't end the program.
	XSync(d, False);
	gio_shmFailed = 0;
	XErrorHandler old = XSetErrorHandler(gio_shmError);
	XShmAttach(d, info);
	XSync(d, False);
	XSetErrorHandler(old);
	// The memory goes away once the program and the server let go.
	shmctl(info->shmid, IPC_RMID, NULL);
	if (gio_shmFailed) {
		shmdt(info->shmaddr);
		img->data = NULL;
		XDestroyImage(img);
		return NULL;
	}
	return img;
}

static void gio_shmDestroy(Display *d, XImage *img, XShmSegmentInfo *info) {
	XShmDetach(d, info);
	XSync(d, False);
	shmdt(info->shmaddr);
	img->data = NULL;
	XDestroyImage(img);
}

static void gio_shmPut(Display *d, Window win, GC gc, XImage *img, int x, int y, int w, int h) {
	XShmPutImage(d, win, gc, img, x, y, x, y, w, h, False);
}

// gio_shmDone waits until the server has read what was sent, so the
// pixels can change again.
static void gio_shmDone(Display *d) {
	XSync(d, False);
}
*/
import "C"

import (
	"errors"
	"image"
	"strconv"
	"time"
	"unsafe"

	"github.com/Poseidoncode/loaves/gpu"
	"github.com/Poseidoncode/loaves/internal/env"
)

// x11CPUContext draws a window with the CPU renderer and hands the X
// server only the part of each frame that changed.
type x11CPUContext struct {
	win    *x11Window
	gc     C.GC
	visual *C.Visual
	depth  C.int
	img    *image.RGBA
	// shm, if not nil, is img as the server sees it, in memory the two
	// share; shmInfo describes that memory.
	shm     *C.XImage
	shmInfo *C.XShmSegmentInfo
	// noShm is set once shared memory failed.
	noShm bool
	// sent tells whether Present sent any pixels.
	sent   bool
	damage image.Rectangle
	known  bool
	// rects, if any, are the parts of damage that changed.
	rects []image.Rectangle
	// whole is set when the next frame must be sent whole.
	whole bool
	// interval is the shortest time between two frames, and last
	// when the last frame was sent.
	interval time.Duration
	last     time.Time
}

// cpuFrameInterval paces frames as a display refreshing 60 times a
// second would, as OpenGL does by waiting for the display; without it,
// animations draw as many frames as the processor allows. LOAVES_CPUFPS
// sets another rate, 0 for none.
func cpuFrameInterval() time.Duration {
	fps := 60
	if v, err := strconv.Atoi(env.Get("CPUFPS")); err == nil && v >= 0 {
		fps = v
	}
	if fps == 0 {
		return 0
	}
	return time.Second / time.Duration(fps)
}

func init() {
	newX11CPUContext = func(w *x11Window) (context, error) {
		d := w.display()
		scr := C.XDefaultScreen(d)
		vis := C.XDefaultVisual(d, scr)
		depth := C.XDefaultDepth(d, scr)
		// The pixels go out as 32-bit words with red, green and blue in
		// the low three bytes, from high to low.
		if (depth != 24 && depth != 32) || vis.red_mask != 0xff0000 || vis.green_mask != 0xff00 || vis.blue_mask != 0xff {
			return nil, errors.New("x11: the screen's pixel format doesn't suit the CPU renderer")
		}
		win, _, _ := w.window()
		gc := C.XCreateGC(d, C.Drawable(win), 0, nil)
		if gc == nil {
			return nil, errors.New("x11: XCreateGC failed")
		}
		return &x11CPUContext{win: w, gc: gc, visual: vis, depth: depth, whole: true, interval: cpuFrameInterval()}, nil
	}
}

func (c *x11CPUContext) API() gpu.API {
	return gpu.CPU{}
}

func (c *x11CPUContext) RenderTarget() (gpu.RenderTarget, error) {
	_, w, h := c.win.window()
	if c.img == nil || c.img.Rect.Dx() != w || c.img.Rect.Dy() != h {
		c.releaseImage()
		c.img = c.newImage(w, h)
		c.whole = true
	}
	// The pixels are drawn in the order the server takes them, so that
	// they go out as drawn.
	return gpu.CPURenderTarget{Image: c.img, BGRA: true}, nil
}

// newImage makes the image frames are drawn into, in memory shared with
// the server where it can: the server then reads the pixels directly,
// without the program writing them to it.
func (c *x11CPUContext) newImage(w, h int) *image.RGBA {
	r := image.Rect(0, 0, w, h)
	if c.noShm || w <= 0 || h <= 0 || env.Get("CPUSHM") == "0" {
		return image.NewRGBA(r)
	}
	if c.shmInfo == nil {
		c.shmInfo = (*C.XShmSegmentInfo)(C.calloc(1, C.size_t(unsafe.Sizeof(C.XShmSegmentInfo{}))))
	}
	img := C.gio_shmCreate(c.win.display(), c.visual, c.depth, C.int(w), C.int(h), c.shmInfo)
	if img == nil {
		c.noShm = true
		return image.NewRGBA(r)
	}
	c.shm = img
	return &image.RGBA{
		Pix:    unsafe.Slice((*byte)(unsafe.Pointer(img.data)), w*h*4),
		Stride: w * 4,
		Rect:   r,
	}
}

func (c *x11CPUContext) releaseImage() {
	if c.shm != nil {
		C.gio_shmDestroy(c.win.display(), c.shm, c.shmInfo)
		c.shm = nil
	}
	c.img = nil
}

// SetDamage is told what changed in the frame just drawn.
func (c *x11CPUContext) SetDamage(r image.Rectangle, known bool) {
	c.damage, c.known = r, known
	c.rects = c.rects[:0]
}

// SetDamageRects is told the rectangles that together cover what
// changed, after SetDamage.
func (c *x11CPUContext) SetDamageRects(rs []image.Rectangle) {
	c.rects = append(c.rects[:0], rs...)
}

func (c *x11CPUContext) Present() error {
	img := c.img
	if img == nil {
		return nil
	}
	// The server may have dropped what the window showed when part of
	// it was covered.
	if c.interval > 0 {
		if d := time.Until(c.last.Add(c.interval)); d > 0 {
			time.Sleep(d)
		}
		c.last = time.Now()
	}
	c.sent = false
	if c.shm != nil {
		defer func() {
			// Wait for the server to have read what was sent from the
			// shared image before the next frame draws in it. Nothing
			// sent needs no wait, and no round trip.
			if c.sent {
				C.gio_shmDone(c.win.display())
			}
		}()
	}
	exposed := c.win.cpuExposed.Swap(false)
	if !c.known || c.whole || exposed {
		c.whole = false
		return c.put(img, img.Rect)
	}
	if len(c.rects) == 0 {
		return c.put(img, c.damage.Intersect(img.Rect))
	}
	for _, r := range c.rects {
		if err := c.put(img, r.Intersect(img.Rect)); err != nil {
			return err
		}
	}
	return nil
}

// put sends the pixels of img in r to the window.
func (c *x11CPUContext) put(img *image.RGBA, r image.Rectangle) error {
	if r.Empty() {
		return nil
	}
	c.sent = true
	d := c.win.display()
	win, _, _ := c.win.window()
	x, y, w, h := C.int(r.Min.X), C.int(r.Min.Y), C.int(r.Dx()), C.int(r.Dy())
	if c.shm != nil {
		C.gio_shmPut(d, win, c.gc, c.shm, x, y, w, h)
		return nil
	}
	data := (*C.char)(unsafe.Pointer(&img.Pix[0]))
	if C.gio_putCPUImage(d, win, c.gc, c.visual, c.depth, data, C.int(img.Rect.Dx()), C.int(img.Rect.Dy()), C.int(img.Stride), x, y, w, h) == 0 {
		return errors.New("x11: XCreateImage failed")
	}
	return nil
}

func (c *x11CPUContext) Refresh() error {
	c.whole = true
	return nil
}

func (c *x11CPUContext) Release() {
	if c.gc != nil {
		C.XFreeGC(c.win.display(), c.gc)
		c.gc = nil
	}
	c.releaseImage()
	if c.shmInfo != nil {
		C.free(unsafe.Pointer(c.shmInfo))
		c.shmInfo = nil
	}
}

func (c *x11CPUContext) Lock() error { return nil }

func (c *x11CPUContext) Unlock() {}
