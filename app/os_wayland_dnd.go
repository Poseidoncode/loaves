// SPDX-License-Identifier: Unlicense OR MIT

//go:build ((linux && !android) || freebsd) && !nowayland

package app

// Files dragged in from a file manager and out to one, by wl_data_device.
//
// Both sides name copying as the only action: a source that moves deletes
// its files once the other side is done with them.

/*
#include <stdlib.h>
#include <wayland-client.h>

extern const struct wl_data_source_listener gio_data_source_listener;
*/
import "C"

import (
	"image"
	"io"
	"slices"
	"unsafe"
)

const uriListType = "text/uri-list"

// wlDrag is the state of the drags of files of one seat.
type wlDrag struct {
	// offer is the drag over win, nil when there is none.
	offer *C.struct_wl_data_offer
	win   *window
	// files is true when it offers text/uri-list.
	files bool
	pos   image.Point

	// source is the drag that starts here, and data what it carries.
	source *C.struct_wl_data_source
	data   []byte
}

// wlDrop is what a drop brought.
type wlDrop struct {
	offer *C.struct_wl_data_offer
	pos   image.Point
	paths []string
}

// DragFiles starts a drag of the files out of the window, from the button
// that is down.
func (w *window) DragFiles(paths []string) error {
	d := w.disp
	if d == nil || d.seat == nil || d.seat.dataDev == nil || d.dataDeviceManager == nil {
		return ErrFileDragUnsupported
	}
	s := d.seat
	if w.pointerBtns == 0 || s.pointerFocus != w {
		return errNoButton
	}
	s.endDragSource()
	s.dnd.source = C.wl_data_device_manager_create_data_source(d.dataDeviceManager)
	s.dnd.data = fileURIList(paths)
	C.wl_data_source_add_listener(s.dnd.source, &C.gio_data_source_listener, unsafe.Pointer(s.seat))
	mime := C.CString(uriListType)
	defer C.free(unsafe.Pointer(mime))
	C.wl_data_source_offer(s.dnd.source, mime)
	C.wl_data_source_set_actions(s.dnd.source, C.WL_DATA_DEVICE_MANAGER_DND_ACTION_COPY)
	C.wl_data_device_start_drag(s.dataDev, s.dnd.source, w.surf, nil, s.pressSerial)
	C.wl_display_flush(d.disp)
	// The pointer now belongs to the drag: the window sees no release.
	w.pointerBtns = 0
	w.inCompositor = false
	return nil
}

func (s *wlSeat) endDragSource() {
	if s.dnd.source != nil {
		C.wl_data_source_destroy(s.dnd.source)
		s.dnd.source, s.dnd.data = nil, nil
	}
}

// destroyOffer destroys an offer that is no longer in s.offers.
func destroyOffer(o *C.struct_wl_data_offer) {
	callbackDelete(unsafe.Pointer(o))
	C.wl_data_offer_destroy(o)
}

// dragEnter takes over the offer of a drag that entered a window.
func (s *wlSeat) dragEnter(serial C.uint32_t, surf *C.struct_wl_surface, x, y C.wl_fixed_t, offer *C.struct_wl_data_offer) {
	s.dragLeave()
	if offer == nil || surf == nil {
		return
	}
	w, ok := callbackLoad(unsafe.Pointer(surf)).(*window)
	if !ok {
		return
	}
	d := &s.dnd
	d.offer, d.win = offer, w
	d.files = slices.Contains(s.offers[offer], uriListType)
	delete(s.offers, offer)
	if !d.files {
		C.wl_data_offer_accept(offer, serial, nil)
		C.wl_data_offer_set_actions(offer, 0, 0)
		return
	}
	mime := C.CString(uriListType)
	defer C.free(unsafe.Pointer(mime))
	C.wl_data_offer_accept(offer, serial, mime)
	C.wl_data_offer_set_actions(offer, C.WL_DATA_DEVICE_MANAGER_DND_ACTION_COPY, C.WL_DATA_DEVICE_MANAGER_DND_ACTION_COPY)
	s.dragAt(x, y)
	w.ProcessEvent(FileDropEvent{Kind: FileDragEnter, Position: d.pos})
}

func (s *wlSeat) dragAt(x, y C.wl_fixed_t) {
	s.dnd.pos = image.Point{
		X: int(fromFixed(x) * float32(s.dnd.win.scale)),
		Y: int(fromFixed(y) * float32(s.dnd.win.scale)),
	}
}

// dragLeave ends the drag over a window, if it wasn't dropped.
func (s *wlSeat) dragLeave() {
	d := &s.dnd
	if d.offer == nil {
		return
	}
	destroyOffer(d.offer)
	d.offer = nil
	if d.files {
		d.win.ProcessEvent(FileDropEvent{Kind: FileDragLeave})
	}
}

// dragDrop reads the files off the event loop: the source may be this
// window, which writes them from the loop.
func (s *wlSeat) dragDrop() {
	d := &s.dnd
	if d.offer == nil || !d.files {
		return
	}
	offer, w, pos := d.offer, d.win, d.pos
	// The drop owns the offer now: the leave that follows must not end it.
	d.offer = nil
	r := receive(offer, uriListType)
	closed := s.disp.closed()
	go func() {
		var data []byte
		if r != nil {
			defer r.Close()
			data, _ = io.ReadAll(io.LimitReader(r, 4<<20))
		}
		select {
		case w.fileDrops <- wlDrop{offer: offer, pos: pos, paths: parseURIList(data)}:
			s.disp.wakeup()
		case <-closed:
		}
	}()
}

// finishDrop tells the source the files arrived, and reports them.
func (w *window) finishDrop(d wlDrop) {
	if len(d.paths) == 0 {
		destroyOffer(d.offer)
		w.ProcessEvent(FileDropEvent{Kind: FileDragLeave})
		return
	}
	C.wl_data_offer_finish(d.offer)
	destroyOffer(d.offer)
	w.ProcessEvent(FileDropEvent{Kind: FileDrop, Position: d.pos, Paths: d.paths})
}
