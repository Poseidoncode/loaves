// SPDX-License-Identifier: Unlicense OR MIT

//go:build linux && !android && !nox11 && !cgo

package app

// Files dragged in from a file manager, by the XDND protocol, version 5,
// as the target of the drag. See
// https://www.freedesktop.org/wiki/Specifications/XDND/.

import (
	"encoding/binary"
	"image"

	"github.com/jezek/xgb/xproto"
)

// xdndVersion is the newest version of the protocol this window speaks.
const xdndVersion = 5

type xdndState struct {
	atoms struct {
		aware, enter, position, status, leave, drop, finished, selection,
		typeList, actionCopy, uriList xproto.Atom
	}
	// source is the window of the program the drag comes from, 0 when no
	// drag is over this window.
	source  xproto.Window
	version uint32
	// files is true when the drag offers text/uri-list.
	files bool
	// entered is true once FileDragEnter was sent.
	entered bool
	// pending is the position of a drop waiting for the files to arrive.
	pending image.Point
	// prop is the property the files are asked to be written in.
	prop xproto.Atom
}

// initXDND announces that the window takes drags.
func (w *x11Window) initXDND() {
	a := &w.dnd.atoms
	a.aware = w.atom("XdndAware")
	a.enter = w.atom("XdndEnter")
	a.position = w.atom("XdndPosition")
	a.status = w.atom("XdndStatus")
	a.leave = w.atom("XdndLeave")
	a.drop = w.atom("XdndDrop")
	a.finished = w.atom("XdndFinished")
	a.selection = w.atom("XdndSelection")
	a.typeList = w.atom("XdndTypeList")
	a.actionCopy = w.atom("XdndActionCopy")
	a.uriList = w.atom("text/uri-list")
	w.dnd.prop = w.atom("GIO_XDND_FILES")
	v := make([]byte, 4)
	binary.LittleEndian.PutUint32(v, xdndVersion)
	xproto.ChangeProperty(w.conn, xproto.PropModeReplace, w.xw, a.aware, xproto.AtomAtom, 32, 1, v)
}

// xdndMessage handles a client message of the protocol. It reports
// whether the message was one.
func (w *x11Window) xdndMessage(e xproto.ClientMessageEvent) bool {
	a := &w.dnd.atoms
	if e.Format != 32 || a.enter == xproto.AtomNone {
		return false
	}
	d := e.Data.Data32
	switch e.Type {
	case a.enter:
		w.dnd.source = xproto.Window(d[0])
		w.dnd.version = d[1] >> 24
		w.dnd.entered = false
		w.dnd.files = false
		types := []xproto.Atom{xproto.Atom(d[2]), xproto.Atom(d[3]), xproto.Atom(d[4])}
		if d[1]&1 != 0 {
			// More than three types: they are in a property of the source.
			if r, err := xproto.GetProperty(w.conn, false, w.dnd.source, a.typeList, xproto.AtomAtom, 0, 1<<12).Reply(); err == nil && r.Format == 32 {
				types = types[:0]
				for i := 0; i+4 <= len(r.Value); i += 4 {
					types = append(types, xproto.Atom(binary.LittleEndian.Uint32(r.Value[i:])))
				}
			}
		}
		for _, t := range types {
			if t == a.uriList {
				w.dnd.files = true
			}
		}
	case a.position:
		if xproto.Window(d[0]) != w.dnd.source {
			return true
		}
		pos := w.dndPosition(d[2])
		if w.dnd.files {
			kind := FileDragMove
			if !w.dnd.entered {
				w.dnd.entered = true
				kind = FileDragEnter
			}
			w.ProcessEvent(FileDropEvent{Kind: kind, Position: pos})
		}
		w.dndReply(w.dnd.files, a.status)
	case a.leave:
		if xproto.Window(d[0]) == w.dnd.source && w.dnd.entered {
			w.ProcessEvent(FileDropEvent{Kind: FileDragLeave})
		}
		w.dndEnd()
	case a.drop:
		if xproto.Window(d[0]) != w.dnd.source {
			return true
		}
		if !w.dnd.files {
			w.dndReply(false, a.finished)
			w.dndEnd()
			return true
		}
		// The files are asked for, and arrive as a SelectionNotify.
		xproto.ConvertSelection(w.conn, w.xw, a.selection, a.uriList, w.dnd.prop, xproto.Timestamp(d[2]))
	default:
		return false
	}
	return true
}

// dndPosition converts the root-window coordinates (x<<16 | y) of an
// XdndPosition to pixels of the window.
func (w *x11Window) dndPosition(packed uint32) image.Point {
	x, y := int16(packed>>16), int16(packed)
	r, err := xproto.TranslateCoordinates(w.conn, w.screen.Root, w.xw, x, y).Reply()
	if err != nil {
		return image.Point{}
	}
	w.dnd.pending = image.Pt(int(r.DstX), int(r.DstY))
	return w.dnd.pending
}

// dndReply sends XdndStatus or XdndFinished to the source.
func (w *x11Window) dndReply(accept bool, typ xproto.Atom) {
	var flags, action uint32
	if accept {
		flags, action = 1, uint32(w.dnd.atoms.actionCopy)
	}
	ev := xproto.ClientMessageEvent{
		Format: 32,
		Window: w.dnd.source,
		Type:   typ,
		Data:   xproto.ClientMessageDataUnionData32New([]uint32{uint32(w.xw), flags, 0, 0, action}),
	}
	xproto.SendEvent(w.conn, false, w.dnd.source, 0, string(ev.Bytes()))
}

func (w *x11Window) dndEnd() {
	w.dnd.source, w.dnd.files, w.dnd.entered = 0, false, false
}

// xdndFiles handles the SelectionNotify that answers a drop. It reports
// whether the event was one.
func (w *x11Window) xdndFiles(e xproto.SelectionNotifyEvent) bool {
	if e.Selection != w.dnd.atoms.selection || w.dnd.source == 0 {
		return false
	}
	var paths []string
	if e.Property != xproto.AtomNone {
		r, err := xproto.GetProperty(w.conn, true, w.xw, e.Property, xproto.GetPropertyTypeAny, 0, 1<<20).Reply()
		if err == nil && r.Format == 8 {
			paths = parseURIList(r.Value)
		}
	}
	w.dndReply(len(paths) > 0, w.dnd.atoms.finished)
	if len(paths) > 0 {
		w.ProcessEvent(FileDropEvent{Kind: FileDrop, Position: w.dnd.pending, Paths: paths})
	}
	w.dndEnd()
	return true
}
