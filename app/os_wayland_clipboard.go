// SPDX-License-Identifier: Unlicense OR MIT

//go:build ((linux && !android) || freebsd) && !nowayland

package app

/*
#include <stdlib.h>
#include <wayland-client.h>

extern const struct wl_data_source_listener gio_data_source_listener;
*/
import "C"

import (
	"bytes"
	"io"
	"os"
	"slices"
	"unsafe"

	"github.com/Poseidoncode/loaves/io/clipboard"
	"github.com/Poseidoncode/loaves/io/transfer"
)

func (w *window) ReadClipboard() { w.ReadClipboardType(clipboard.Text) }

// ReadClipboardType asks the selection owner for one format. The owner
// writes it to a pipe, which is read off the event loop so that a slow one
// doesn't block it.
func (w *window) ReadClipboardType(typ string) {
	d := w.disp
	if d.pastes[typ] {
		// The answer on its way serves this paste too.
		return
	}
	r := d.receiveClipboard(typ)
	if r == nil {
		// A text paste of nothing is dropped; the other formats are
		// answered with no data.
		if typ != clipboard.Text {
			w.ProcessEvent(transfer.DataEvent{Type: typ, Open: emptyData})
		}
		return
	}
	if d.pastes == nil {
		d.pastes = make(map[string]bool)
	}
	d.pastes[typ] = true
	closed := d.closed()
	go func() {
		defer r.Close()
		data, _ := io.ReadAll(r)
		e := transfer.DataEvent{
			Type: typ,
			Open: func() io.ReadCloser {
				return io.NopCloser(bytes.NewReader(data))
			},
		}
		select {
		case w.clipReads <- e:
			d.wakeup()
		case <-closed:
		}
	}()
}

// receiveClipboard returns the pipe the clipboard arrives on in the format
// typ, or nil if it has no such format.
func (d *wlDisplay) receiveClipboard(typ string) io.ReadCloser {
	s := d.seat
	if s == nil || s.clipboard == nil {
		return nil
	}
	mime := s.mimeType
	if kind := clipboard.Kind(typ); kind != clipboard.Text {
		offered := s.offers[s.clipboard]
		i := slices.IndexFunc(offered, func(m string) bool { return clipboard.Kind(m) == kind })
		if i == -1 {
			return nil
		}
		mime = offered[i]
	}
	if mime == "" {
		return nil
	}
	return receive(s.clipboard, mime)
}

// closed returns the channel that is closed with the display.
func (d *wlDisplay) closed() chan struct{} {
	if d.readClipClose == nil {
		d.readClipClose = make(chan struct{})
	}
	return d.readClipClose
}

// receive returns the pipe the offer's data arrives on as mime, or nil.
func receive(offer *C.struct_wl_data_offer, mime string) io.ReadCloser {
	r, w, err := os.Pipe()
	if err != nil {
		return nil
	}
	// wl_data_offer_receive performs an implicit dup(2) of the write end
	// of the pipe. Close our version.
	defer w.Close()
	cmime := C.CString(mime)
	defer C.free(unsafe.Pointer(cmime))
	C.wl_data_offer_receive(offer, cmime, C.int(w.Fd()))
	return r
}

func (w *window) WriteClipboard(mime string, s []byte) {
	w.WriteClipboardItems([]clipboard.Item{{Type: mime, Data: s}})
}

// WriteClipboardItems takes the selection and offers every item in its
// own format.
func (w *window) WriteClipboardItems(items []clipboard.Item) {
	d := w.disp
	s := d.seat
	if s == nil {
		return
	}
	// Clear the old offer.
	if s.source != nil {
		C.wl_data_source_destroy(s.source)
		s.source = nil
	}
	s.content, s.hasText, s.formats = nil, false, nil
	if d.dataDeviceManager == nil || s.dataDev == nil {
		return
	}
	s.source = C.wl_data_device_manager_create_data_source(d.dataDeviceManager)
	C.wl_data_source_add_listener(s.source, &C.gio_data_source_listener, unsafe.Pointer(s.seat))
	offer := func(mime string) {
		cmime := C.CString(mime)
		defer C.free(unsafe.Pointer(cmime))
		C.wl_data_source_offer(s.source, cmime)
	}
	for _, it := range items {
		kind := clipboard.Kind(it.Type)
		if kind == clipboard.Text {
			s.content, s.hasText = it.Data, true
			for _, mime := range clipboardMimeTypes {
				offer(mime)
			}
			continue
		}
		if s.formats == nil {
			s.formats = make(map[string][]byte)
		}
		s.formats[kind] = it.Data
		offer(kind)
	}
	C.wl_data_device_set_selection(s.dataDev, s.source, s.serial)
}

// dataFor returns what the selection offers as mime.
func (s *wlSeat) dataFor(mime string) []byte {
	if s.hasText && slices.Contains(clipboardMimeTypes, mime) {
		return s.content
	}
	return s.formats[mime]
}
