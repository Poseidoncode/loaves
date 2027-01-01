// SPDX-License-Identifier: Unlicense OR MIT

//go:build ((linux && !android) || freebsd || openbsd) && !nox11

package app

/*
#include <X11/Xlib.h>

static int gio_dropXError(Display *dpy, XErrorEvent *e) {
	return 0;
}

static XErrorHandler gio_dropXErrors(void) {
	return XSetErrorHandler(gio_dropXError);
}
*/
import "C"

import (
	"bytes"
	"io"
	"sync"
	"unsafe"

	"github.com/Poseidoncode/loaves/io/clipboard"
	"github.com/Poseidoncode/loaves/io/transfer"
)

// x11ErrorMu serializes changes of the X error handler, of which there is
// one for the whole process.
var x11ErrorMu sync.Mutex

// forgiving calls f, which writes to another program's window. The window
// may be gone by then, and Xlib's own handler would end this program.
func (w *x11Window) forgiving(f func()) {
	x11ErrorMu.Lock()
	defer x11ErrorMu.Unlock()
	C.XSync(w.x, C.False)
	old := C.gio_dropXErrors()
	defer C.XSetErrorHandler(old)
	f()
	C.XSync(w.x, C.False)
}

// x11Clipboard is what a window offers to paste, and the transfers under
// way in both directions.
type x11Clipboard struct {
	content []byte
	hasText bool
	// formats is what is offered besides text, by the atom of the MIME type.
	formats map[C.Atom][]byte
	// reads are the pastes that wait for the owner, by target.
	reads map[C.Atom]*clipRead
	// outgoing are the large pastes being handed over in parts.
	outgoing map[incrKey]*incrTransfer
}

// clipRead is a paste of one format that waits for the owner.
type clipRead struct {
	typ  string
	prop C.Atom
	// incoming collects a large paste that arrives in parts.
	incoming []byte
	incr     bool
}

// incrChunk is the size of each part of a large clipboard transfer.
const incrChunk = 64 << 10

type incrKey struct {
	window C.Window
	prop   C.Atom
}

type incrTransfer struct {
	data   []byte
	target C.Atom
}

func (w *x11Window) ReadClipboard() { w.ReadClipboardType(clipboard.Text) }

// ReadClipboardType asks the selection owner for one format. The answer
// arrives as a SelectionNotify, in parts when it is large.
func (w *x11Window) ReadClipboardType(typ string) {
	target, prop := w.atoms.utf8string, w.atoms.clipboardContent
	if kind := clipboard.Kind(typ); kind != clipboard.Text {
		target, prop = w.atom(kind, false), w.atom("LOAVES_CLIPBOARD_"+kind, false)
	}
	if w.clipboard.reads == nil {
		w.clipboard.reads = make(map[C.Atom]*clipRead)
	}
	// This forgets an earlier paste in parts that never completed.
	w.clipboard.reads[target] = &clipRead{typ: typ, prop: prop}
	C.XDeleteProperty(w.x, w.xw, prop)
	C.XConvertSelection(w.x, w.atoms.clipboard, target, prop, w.xw, C.CurrentTime)
}

func (w *x11Window) WriteClipboard(mime string, s []byte) {
	w.WriteClipboardItems([]clipboard.Item{{Type: mime, Data: s}})
}

// WriteClipboardItems takes the selections and offers every item in its
// own format.
func (w *x11Window) WriteClipboardItems(items []clipboard.Item) {
	w.clipboard.content, w.clipboard.hasText = nil, false
	w.clipboard.formats = nil
	for _, it := range items {
		kind := clipboard.Kind(it.Type)
		if kind == clipboard.Text {
			w.clipboard.content, w.clipboard.hasText = it.Data, true
			continue
		}
		if w.clipboard.formats == nil {
			w.clipboard.formats = make(map[C.Atom][]byte)
		}
		w.clipboard.formats[w.atom(kind, false)] = it.Data
	}
	C.XSetSelectionOwner(w.x, w.atoms.clipboard, w.xw, C.CurrentTime)
	C.XSetSelectionOwner(w.x, w.atoms.primary, w.xw, C.CurrentTime)
}

// selectionNotify takes the owner's answer to a paste.
func (w *x11Window) selectionNotify(e *C.XSelectionEvent) {
	rd := w.clipboard.reads[e.target]
	if rd == nil || e.selection != w.atoms.clipboard {
		return
	}
	text := clipboard.Kind(rd.typ) == clipboard.Text
	var (
		data []byte
		typ  C.Atom
		ok   bool
	)
	if e.property != C.None {
		data, typ, ok = w.readProperty(e.property, false)
	}
	if ok && typ == w.atoms.incr {
		// A large paste arrives in parts: each time the property is
		// deleted, the owner writes the next part, and an empty part
		// ends it.
		rd.incr = true
		rd.incoming = rd.incoming[:0]
		C.XDeleteProperty(w.x, w.xw, e.property)
		return
	}
	delete(w.clipboard.reads, e.target)
	// Some owners answer every target with the one thing they hold
	// (xclip does), so the reply must be of the type that was asked.
	want := e.target
	if text {
		want = w.atoms.utf8string
	}
	switch {
	case ok && typ == want:
		w.deliverData(rd.typ, data)
	case !text:
		// The owner has no such format. A text paste is dropped; the
		// others are answered with no data.
		w.deliverData(rd.typ, nil)
	}
}

// selectionRequest answers a program that pastes what this window offers.
func (w *x11Window) selectionRequest(e *C.XSelectionRequestEvent) {
	if (e.selection != w.atoms.clipboard && e.selection != w.atoms.primary) || e.property == C.None {
		// Unsupported clipboard or obsolete requestor.
		return
	}
	notify := func(property C.Atom) {
		var xev C.XEvent
		ev := (*C.XSelectionEvent)(unsafe.Pointer(&xev))
		*ev = C.XSelectionEvent{
			_type:     C.SelectionNotify,
			display:   e.display,
			requestor: e.requestor,
			selection: e.selection,
			target:    e.target,
			property:  property,
			time:      e.time,
		}
		C.XSendEvent(w.x, e.requestor, 0, 0, &xev)
	}
	var c []byte
	switch e.target {
	case w.atoms.targets:
		formats := []C.long{C.long(w.atoms.targets)}
		if w.clipboard.hasText {
			formats = append(formats,
				C.long(w.atoms.utf8string),
				C.long(w.atoms.plaintext),
				// GTK clients need this.
				C.long(w.atoms.gtk_text_buffer_contents),
			)
		}
		for a := range w.clipboard.formats {
			formats = append(formats, C.long(a))
		}
		C.XChangeProperty(w.x, e.requestor, e.property, w.atoms.atom,
			32 /* bitwidth of formats */, C.PropModeReplace,
			(*C.uchar)(unsafe.Pointer(&formats[0])), C.int(len(formats)),
		)
		notify(e.property)
		return
	case w.atoms.plaintext, w.atoms.utf8string, w.atoms.gtk_text_buffer_contents:
		if !w.clipboard.hasText {
			notify(C.None)
			return
		}
		c = w.clipboard.content
	default:
		var ok bool
		if c, ok = w.clipboard.formats[e.target]; !ok {
			// Refuse the format, or the requestor waits for an answer.
			notify(C.None)
			return
		}
	}
	if len(c) > incrChunk {
		// Too large for one request: send it in parts. The requestor
		// deletes the property after reading each part.
		if w.clipboard.outgoing == nil {
			w.clipboard.outgoing = make(map[incrKey]*incrTransfer)
		}
		w.clipboard.outgoing[incrKey{e.requestor, e.property}] = &incrTransfer{data: c, target: e.target}
		if e.requestor != w.xw {
			// Our own window already reports property changes.
			C.XSelectInput(w.x, e.requestor, C.PropertyChangeMask)
		}
		size := C.long(len(c))
		C.XChangeProperty(w.x, e.requestor, e.property, w.atoms.incr, 32, C.PropModeReplace,
			(*C.uchar)(unsafe.Pointer(&size)), 1)
		notify(e.property)
		return
	}
	w.setBytes(e.requestor, e.property, e.target, c)
	notify(e.property)
}

func (w *x11Window) setBytes(win C.Window, prop, typ C.Atom, data []byte) {
	C.XChangeProperty(w.x, win, prop, typ, 8 /* bitwidth */, C.PropModeReplace,
		(*C.uchar)(unsafe.Pointer(unsafe.SliceData(data))), C.int(len(data)))
}

// propertyChanged moves a transfer in parts along.
func (w *x11Window) propertyChanged(e *C.XPropertyEvent) {
	switch {
	case e.window == w.xw && e.state == C.PropertyNewValue:
		for target, rd := range w.clipboard.reads {
			if !rd.incr || rd.prop != e.atom {
				continue
			}
			data, _, ok := w.readProperty(e.atom, true)
			switch {
			case !ok:
				delete(w.clipboard.reads, target)
			case len(data) == 0:
				delete(w.clipboard.reads, target)
				w.deliverData(rd.typ, rd.incoming)
			default:
				rd.incoming = append(rd.incoming, data...)
			}
			return
		}
	case e.state == C.PropertyDelete:
		k := incrKey{e.window, e.atom}
		t, ok := w.clipboard.outgoing[k]
		if !ok {
			return
		}
		n := min(len(t.data), incrChunk)
		w.forgiving(func() {
			w.setBytes(k.window, k.prop, t.target, t.data[:n])
			if n == 0 && k.window != w.xw {
				C.XSelectInput(w.x, k.window, C.NoEventMask)
			}
		})
		t.data = t.data[n:]
		if n == 0 {
			// The empty part ended the transfer.
			delete(w.clipboard.outgoing, k)
		}
	}
}

// deliverData hands the clipboard's data in one format to the handlers
// waiting for it. Text arrives as clipboard.Text.
func (w *x11Window) deliverData(typ string, data []byte) {
	if clipboard.Kind(typ) == clipboard.Text {
		typ = clipboard.Text
	}
	w.ProcessEvent(transfer.DataEvent{
		Type: typ,
		Open: func() io.ReadCloser {
			return io.NopCloser(bytes.NewReader(data))
		},
	})
}
