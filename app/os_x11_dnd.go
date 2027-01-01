// SPDX-License-Identifier: Unlicense OR MIT

//go:build ((linux && !android) || freebsd || openbsd) && !nox11

package app

// The X requests of XDND, see os_x11_xdnd.go. The protocol names other
// programs' windows, which may be gone at any time: call into it through
// forgiving.

/*
#include <stdlib.h>
#include <X11/Xlib.h>
#include <X11/Xatom.h>
*/
import "C"

import (
	"image"
	"unsafe"
)

// DragFiles starts a drag of the files out of the window, from the button
// that is down.
func (w *x11Window) DragFiles(paths []string) error {
	if w.pointerBtns == 0 {
		return errNoButton
	}
	var err error
	w.forgiving(func() { err = w.dnd.start(paths) })
	if err == nil {
		// The pointer now belongs to the drag: the window sees no
		// release.
		w.pointerBtns = 0
	}
	return err
}

// dndClientMessage passes a client message on to the drags. It reports
// whether the message was theirs.
func (w *x11Window) dndClientMessage(e *C.XClientMessageEvent) (ok bool) {
	if e.format != 32 {
		return false
	}
	l := (*[5]C.long)(unsafe.Pointer(&e.data))
	var d [5]uint32
	for i := range d {
		d[i] = uint32(l[i])
	}
	w.forgiving(func() { ok = w.dnd.message(uint32(e.message_type), d) })
	return ok
}

func (w *x11Window) dndAtom(name string) uint32 { return uint32(w.atom(name, false)) }

func (w *x11Window) dndSend(dst, typ uint32, data [5]uint32) {
	var xev C.XEvent
	ev := (*C.XClientMessageEvent)(unsafe.Pointer(&xev))
	ev._type = C.ClientMessage
	ev.window = C.Window(dst)
	ev.message_type = C.Atom(typ)
	ev.format = 32
	l := (*[5]C.long)(unsafe.Pointer(&ev.data))
	for i, v := range data {
		l[i] = C.long(v)
	}
	C.XSendEvent(w.x, C.Window(dst), C.False, C.NoEventMask, &xev)
}

// property reads a property, of at most 4 MiB. Values of format 32 are
// longs, as Xlib returns them.
func (w *x11Window) property(win C.Window, prop, typ C.Atom, del bool) (data []byte, longs []uint32) {
	var (
		actual   C.Atom
		format   C.int
		n, after C.ulong
		value    *C.uchar
	)
	remove := C.Bool(C.False)
	if del {
		remove = C.True
	}
	if C.XGetWindowProperty(w.x, win, prop, 0, 1<<20, remove, typ, &actual, &format, &n, &after, &value) != C.Success || value == nil {
		return nil, nil
	}
	defer C.XFree(unsafe.Pointer(value))
	switch format {
	case 8:
		data = C.GoBytes(unsafe.Pointer(value), C.int(n))
	case 32:
		for _, v := range unsafe.Slice((*C.long)(unsafe.Pointer(value)), int(n)) {
			longs = append(longs, uint32(v))
		}
	}
	return data, longs
}

func (w *x11Window) dndAtoms(win, prop uint32) []uint32 {
	_, l := w.property(C.Window(win), C.Atom(prop), C.XA_ATOM, false)
	return l
}

func (w *x11Window) dndTake(prop uint32) []byte {
	data, _ := w.property(w.xw, C.Atom(prop), C.AnyPropertyType, true)
	return data
}

func (w *x11Window) dndSetProperty(win, prop, typ uint32, data []byte) {
	w.setBytes(C.Window(win), C.Atom(prop), C.Atom(typ), data)
}

func (w *x11Window) dndSetAtoms(win, prop, typ uint32, atoms []uint32) {
	l := make([]C.long, len(atoms))
	for i, a := range atoms {
		l[i] = C.long(a)
	}
	C.XChangeProperty(w.x, C.Window(win), C.Atom(prop), C.Atom(typ), 32, C.PropModeReplace,
		(*C.uchar)(unsafe.Pointer(unsafe.SliceData(l))), C.int(len(l)))
}

func (w *x11Window) dndConvert(selection, target, prop, time uint32) {
	C.XConvertSelection(w.x, C.Atom(selection), C.Atom(target), C.Atom(prop), w.xw, C.Time(time))
}

func (w *x11Window) dndNotify(requestor, selection, target, prop, time uint32) {
	var xev C.XEvent
	ev := (*C.XSelectionEvent)(unsafe.Pointer(&xev))
	ev._type = C.SelectionNotify
	ev.requestor = C.Window(requestor)
	ev.selection = C.Atom(selection)
	ev.target = C.Atom(target)
	ev.property = C.Atom(prop)
	ev.time = C.Time(time)
	C.XSendEvent(w.x, C.Window(requestor), C.False, C.NoEventMask, &xev)
}

func (w *x11Window) dndTranslate(win uint32, x, y int) (uint32, image.Point) {
	root := C.XDefaultRootWindow(w.x)
	dst := C.Window(win)
	if dst == 0 {
		dst = root
	}
	var dx, dy C.int
	var child C.Window
	if C.XTranslateCoordinates(w.x, root, dst, C.int(x), C.int(y), &dx, &dy, &child) == 0 {
		return 0, image.Point{}
	}
	return uint32(child), image.Pt(int(dx), int(dy))
}

func (w *x11Window) dndGrab(selection uint32) bool {
	const mask = C.ButtonReleaseMask | C.PointerMotionMask | C.ButtonMotionMask
	if C.XGrabPointer(w.x, w.xw, C.False, mask, C.GrabModeAsync, C.GrabModeAsync, C.None, C.None, C.CurrentTime) != C.GrabSuccess {
		return false
	}
	// Escape must reach this window wherever the pointer is. A refused
	// keyboard grab only costs that.
	C.XGrabKeyboard(w.x, w.xw, C.False, C.GrabModeAsync, C.GrabModeAsync, C.CurrentTime)
	C.XSetSelectionOwner(w.x, C.Atom(selection), w.xw, C.CurrentTime)
	return true
}

func (w *x11Window) dndUngrab() {
	C.XUngrabPointer(w.x, C.CurrentTime)
	C.XUngrabKeyboard(w.x, C.CurrentTime)
}
