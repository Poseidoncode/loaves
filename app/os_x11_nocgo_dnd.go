// SPDX-License-Identifier: Unlicense OR MIT

//go:build linux && !android && !nox11 && !cgo

package app

// The X requests of XDND, see os_x11_xdnd.go.

import (
	"encoding/binary"
	"image"

	"github.com/jezek/xgb/xproto"
)

// DragFiles starts a drag of the files out of the window, from the button
// that is down.
func (w *x11Window) DragFiles(paths []string) error {
	if w.pointerBtns == 0 {
		return errNoButton
	}
	if err := w.dnd.start(paths); err != nil {
		return err
	}
	// The pointer now belongs to the drag: the window sees no release.
	w.pointerBtns = 0
	return nil
}

// dndClientMessage passes a client message on to the drags. It reports
// whether the message was theirs.
func (w *x11Window) dndClientMessage(e xproto.ClientMessageEvent) bool {
	if e.Format != 32 {
		return false
	}
	var d [5]uint32
	copy(d[:], e.Data.Data32)
	return w.dnd.message(uint32(e.Type), d)
}

func (w *x11Window) dndAtom(name string) uint32 { return uint32(w.atom(name)) }

func (w *x11Window) dndSend(dst, typ uint32, data [5]uint32) {
	ev := xproto.ClientMessageEvent{
		Format: 32,
		Window: xproto.Window(dst),
		Type:   xproto.Atom(typ),
		Data:   xproto.ClientMessageDataUnionData32New(data[:]),
	}
	xproto.SendEvent(w.conn, false, xproto.Window(dst), 0, string(ev.Bytes()))
}

func (w *x11Window) dndAtoms(win, prop uint32) []uint32 {
	r, err := xproto.GetProperty(w.conn, false, xproto.Window(win), xproto.Atom(prop), xproto.AtomAtom, 0, 1<<12).Reply()
	if err != nil || r.Format != 32 {
		return nil
	}
	var l []uint32
	for i := 0; i+4 <= len(r.Value); i += 4 {
		l = append(l, binary.LittleEndian.Uint32(r.Value[i:]))
	}
	return l
}

func (w *x11Window) dndTake(prop uint32) []byte {
	r, err := xproto.GetProperty(w.conn, true, w.xw, xproto.Atom(prop), xproto.GetPropertyTypeAny, 0, 1<<20).Reply()
	if err != nil || r.Format != 8 {
		return nil
	}
	return r.Value
}

func (w *x11Window) dndSetProperty(win, prop, typ uint32, data []byte) {
	xproto.ChangeProperty(w.conn, xproto.PropModeReplace, xproto.Window(win), xproto.Atom(prop), xproto.Atom(typ), 8, uint32(len(data)), data)
}

func (w *x11Window) dndSetAtoms(win, prop, typ uint32, atoms []uint32) {
	buf := make([]byte, 4*len(atoms))
	for i, a := range atoms {
		binary.LittleEndian.PutUint32(buf[4*i:], a)
	}
	xproto.ChangeProperty(w.conn, xproto.PropModeReplace, xproto.Window(win), xproto.Atom(prop), xproto.Atom(typ), 32, uint32(len(atoms)), buf)
}

func (w *x11Window) dndConvert(selection, target, prop, time uint32) {
	xproto.ConvertSelection(w.conn, w.xw, xproto.Atom(selection), xproto.Atom(target), xproto.Atom(prop), xproto.Timestamp(time))
}

func (w *x11Window) dndNotify(requestor, selection, target, prop, time uint32) {
	ev := xproto.SelectionNotifyEvent{
		Time: xproto.Timestamp(time), Requestor: xproto.Window(requestor),
		Selection: xproto.Atom(selection), Target: xproto.Atom(target), Property: xproto.Atom(prop),
	}
	xproto.SendEvent(w.conn, false, xproto.Window(requestor), 0, string(ev.Bytes()))
}

func (w *x11Window) dndTranslate(win uint32, x, y int) (uint32, image.Point) {
	dst := xproto.Window(win)
	if dst == 0 {
		dst = w.screen.Root
	}
	r, err := xproto.TranslateCoordinates(w.conn, w.screen.Root, dst, int16(x), int16(y)).Reply()
	if err != nil {
		return 0, image.Point{}
	}
	return uint32(r.Child), image.Pt(int(r.DstX), int(r.DstY))
}

func (w *x11Window) dndGrab(selection uint32) bool {
	r, err := xproto.GrabPointer(w.conn, false, w.xw,
		xproto.EventMaskButtonRelease|xproto.EventMaskPointerMotion|xproto.EventMaskButtonMotion,
		xproto.GrabModeAsync, xproto.GrabModeAsync, xproto.WindowNone, xproto.CursorNone,
		xproto.TimeCurrentTime).Reply()
	if err != nil || r.Status != xproto.GrabStatusSuccess {
		return false
	}
	// Escape must reach this window wherever the pointer is. A refused
	// keyboard grab only costs that.
	xproto.GrabKeyboard(w.conn, false, w.xw, xproto.TimeCurrentTime, xproto.GrabModeAsync, xproto.GrabModeAsync)
	xproto.SetSelectionOwner(w.conn, w.xw, xproto.Atom(selection), xproto.TimeCurrentTime)
	return true
}

func (w *x11Window) dndUngrab() {
	xproto.UngrabPointer(w.conn, xproto.TimeCurrentTime)
	xproto.UngrabKeyboard(w.conn, xproto.TimeCurrentTime)
}
