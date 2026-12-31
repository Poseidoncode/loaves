// SPDX-License-Identifier: Unlicense OR MIT

//go:build linux && !android && !nox11 && !cgo

package app

// Files dragged out to other programs, by the XDND protocol, version 5, as
// the source of the drag. See
// https://www.freedesktop.org/wiki/Specifications/XDND/.

import (
	"encoding/binary"

	"github.com/jezek/xgb/xproto"
)

// xdndDrag is a drag of files that starts in this window.
type xdndDrag struct {
	// active is true from DragFiles until the pointer is released and the
	// target has answered.
	active bool
	// holding is true while the pointer is grabbed.
	holding bool
	// data is the text/uri-list the target asks for.
	data []byte
	// target is the window under the pointer that takes drags, 0 for none.
	target  xproto.Window
	version uint32
	// accepted is the target's latest answer to a position.
	accepted bool
	// waiting is true between an XdndPosition and its XdndStatus; a newer
	// position waits in queued.
	waiting    bool
	queued     bool
	qx, qy     int16
	qt         xproto.Timestamp
	lastTime   xproto.Timestamp
	releasing  bool // the button was released while waiting for a status
	dropped    bool // XdndDrop sent, XdndFinished not yet received
	relX, relY int16
}

// DragFiles starts a drag of the files out of the window, from the button
// that is down.
func (w *x11Window) DragFiles(paths []string) error {
	if w.pointerBtns == 0 {
		return errNoButton
	}
	a := &w.dnd.atoms
	if a.selection == xproto.AtomNone {
		return ErrFileDragUnsupported
	}
	d := &w.dndOut
	*d = xdndDrag{active: true, data: fileURIList(paths)}
	r, err := xproto.GrabPointer(w.conn, false, w.xw,
		xproto.EventMaskButtonRelease|xproto.EventMaskPointerMotion|xproto.EventMaskButtonMotion,
		xproto.GrabModeAsync, xproto.GrabModeAsync, xproto.WindowNone, xproto.CursorNone,
		xproto.TimeCurrentTime).Reply()
	if err != nil || r.Status != xproto.GrabStatusSuccess {
		*d = xdndDrag{}
		return errNoButton
	}
	d.holding = true
	// Escape must reach this window wherever the pointer is. A refused
	// keyboard grab only costs that.
	xproto.GrabKeyboard(w.conn, false, w.xw, xproto.TimeCurrentTime, xproto.GrabModeAsync, xproto.GrabModeAsync)
	xproto.SetSelectionOwner(w.conn, w.xw, a.selection, xproto.TimeCurrentTime)
	// The pointer now belongs to the drag: the window sees no release.
	w.pointerBtns = 0
	return nil
}

// dragMotion follows the pointer during a drag out.
func (w *x11Window) dragMotion(rx, ry int16, t xproto.Timestamp) {
	d := &w.dndOut
	d.lastTime = t
	win, version := w.dndFindTarget(rx, ry)
	if win != d.target {
		if d.target != 0 {
			w.dndSend(d.target, w.dnd.atoms.leave, [5]uint32{uint32(w.xw)})
		}
		d.target, d.version = win, version
		d.accepted, d.waiting, d.queued = false, false, false
		if win != 0 {
			flags := version << 24
			w.dndSend(win, w.dnd.atoms.enter, [5]uint32{uint32(w.xw), flags, uint32(w.dnd.atoms.uriList)})
		}
	}
	if d.target == 0 {
		return
	}
	if d.waiting {
		d.queued, d.qx, d.qy, d.qt = true, rx, ry, t
		return
	}
	w.dndPositionSend(rx, ry, t)
}

func (w *x11Window) dndPositionSend(rx, ry int16, t xproto.Timestamp) {
	d := &w.dndOut
	d.waiting = true
	pos := uint32(uint16(rx))<<16 | uint32(uint16(ry))
	w.dndSend(d.target, w.dnd.atoms.position, [5]uint32{uint32(w.xw), 0, pos, uint32(t), uint32(w.dnd.atoms.actionCopy)})
}

// dragRelease ends the drag at the release of the button.
func (w *x11Window) dragRelease(rx, ry int16, t xproto.Timestamp) {
	d := &w.dndOut
	if d.holding {
		w.dragUngrab()
	}
	d.lastTime = t
	if d.waiting && !d.accepted {
		// The target has not said yet whether it takes the files.
		d.releasing = true
		return
	}
	w.dragFinishRelease()
}

func (w *x11Window) dragFinishRelease() {
	d := &w.dndOut
	d.releasing = false
	if d.target != 0 && d.accepted {
		d.dropped = true
		w.dndSend(d.target, w.dnd.atoms.drop, [5]uint32{uint32(w.xw), 0, uint32(d.lastTime)})
		return
	}
	w.dragCancel()
}

func (w *x11Window) dragUngrab() {
	xproto.UngrabPointer(w.conn, xproto.TimeCurrentTime)
	xproto.UngrabKeyboard(w.conn, xproto.TimeCurrentTime)
	w.dndOut.holding = false
}

// dragCancel abandons the drag.
func (w *x11Window) dragCancel() {
	d := &w.dndOut
	if d.holding {
		w.dragUngrab()
	}
	if d.target != 0 {
		w.dndSend(d.target, w.dnd.atoms.leave, [5]uint32{uint32(w.xw)})
	}
	*d = xdndDrag{}
}

// dragMessage handles the answers of the target of a drag out. It reports
// whether the message was one.
func (w *x11Window) dragMessage(e xproto.ClientMessageEvent) bool {
	d := &w.dndOut
	a := &w.dnd.atoms
	if !d.active || e.Format != 32 || (e.Type != a.status && e.Type != a.finished) {
		return false
	}
	m := e.Data.Data32
	if xproto.Window(m[0]) != d.target {
		return true
	}
	switch e.Type {
	case a.status:
		d.accepted, d.waiting = m[1]&1 != 0, false
		if d.releasing {
			w.dragFinishRelease()
		} else if d.queued {
			d.queued = false
			w.dndPositionSend(d.qx, d.qy, d.qt)
		}
	case a.finished:
		if d.dropped {
			*d = xdndDrag{}
		}
	}
	return true
}

// dragSelection answers the target's request for the files. It reports
// whether the request was for the drag.
func (w *x11Window) dragSelection(e xproto.SelectionRequestEvent) bool {
	d := &w.dndOut
	a := &w.dnd.atoms
	if e.Selection != a.selection {
		return false
	}
	reply := func(prop xproto.Atom) {
		ev := xproto.SelectionNotifyEvent{
			Time: e.Time, Requestor: e.Requestor, Selection: e.Selection,
			Target: e.Target, Property: prop,
		}
		xproto.SendEvent(w.conn, false, e.Requestor, 0, string(ev.Bytes()))
	}
	prop := e.Property
	if prop == xproto.AtomNone {
		prop = e.Target
	}
	switch {
	case !d.active:
		reply(xproto.AtomNone)
	case e.Target == w.atoms.targets:
		buf := make([]byte, 4)
		binary.LittleEndian.PutUint32(buf, uint32(a.uriList))
		xproto.ChangeProperty(w.conn, xproto.PropModeReplace, e.Requestor, prop, w.atoms.atom, 32, 1, buf)
		reply(prop)
	case e.Target == a.uriList:
		xproto.ChangeProperty(w.conn, xproto.PropModeReplace, e.Requestor, prop, a.uriList, 8, uint32(len(d.data)), d.data)
		reply(prop)
	default:
		reply(xproto.AtomNone)
	}
	return true
}

// dndFindTarget returns the deepest window under the root coordinates that
// takes drags, and the protocol version it speaks.
func (w *x11Window) dndFindTarget(rx, ry int16) (xproto.Window, uint32) {
	var found xproto.Window
	var version uint32
	cur := w.screen.Root
	for depth := 0; depth < 32; depth++ {
		if v, ok := w.dndAware(cur); ok {
			found, version = cur, v
		}
		r, err := xproto.TranslateCoordinates(w.conn, w.screen.Root, cur, rx, ry).Reply()
		if err != nil || r.Child == 0 {
			break
		}
		cur = r.Child
	}
	if version > xdndVersion {
		version = xdndVersion
	}
	if version < 3 {
		return 0, 0
	}
	return found, version
}

func (w *x11Window) dndAware(win xproto.Window) (uint32, bool) {
	r, err := xproto.GetProperty(w.conn, false, win, w.dnd.atoms.aware, xproto.AtomAtom, 0, 1).Reply()
	if err != nil || r.Format != 32 || len(r.Value) < 4 {
		return 0, false
	}
	return binary.LittleEndian.Uint32(r.Value), true
}

// dndSend sends a client message of the protocol to a window.
func (w *x11Window) dndSend(dst xproto.Window, typ xproto.Atom, data [5]uint32) {
	ev := xproto.ClientMessageEvent{
		Format: 32,
		Window: dst,
		Type:   typ,
		Data:   xproto.ClientMessageDataUnionData32New(data[:]),
	}
	xproto.SendEvent(w.conn, false, dst, 0, string(ev.Bytes()))
}
