// SPDX-License-Identifier: Unlicense OR MIT

//go:build ((linux && !android) || freebsd || openbsd) && !nox11

package app

// Files dragged in from a file manager and out to one, by the XDND
// protocol, version 5. See
// https://www.freedesktop.org/wiki/Specifications/XDND/.
//
// The protocol is here; the drivers, with and without cgo, provide the X
// requests it needs through xdndPort.

import "image"

// xdndVersion is the newest version of the protocol this window speaks.
const xdndVersion = 5

// escapeKeysym is the keysym of the Escape key.
const escapeKeysym = 0xff1b

// xdndPort is what the protocol asks of an X11 driver. Windows and atoms
// are their X identifiers.
type xdndPort interface {
	dndAtom(name string) uint32
	// dndSend sends a client message of 32 bit values to a window.
	dndSend(dst, typ uint32, data [5]uint32)
	// dndAtoms reads a property that is a list of atoms or numbers.
	dndAtoms(win, prop uint32) []uint32
	// dndTake reads a property of bytes of this window and deletes it.
	dndTake(prop uint32) []byte
	// dndSetProperty writes a property of format 8, or of format 32 with
	// the values of atoms.
	dndSetProperty(win, prop, typ uint32, data []byte)
	dndSetAtoms(win, prop, typ uint32, atoms []uint32)
	// dndConvert asks for the selection as target, to arrive in prop.
	dndConvert(selection, target, prop, time uint32)
	// dndNotify answers a request for the selection.
	dndNotify(requestor, selection, target, prop, time uint32)
	// dndTranslate converts root window coordinates to win's, and returns
	// the child of win that is there. A win of 0 is the root.
	dndTranslate(win uint32, x, y int) (child uint32, pos image.Point)
	// dndGrab takes the pointer, and the keyboard if it can, and owns the
	// selection. It reports whether it got the pointer.
	dndGrab(selection uint32) bool
	dndUngrab()
}

// xdnd is the state of the drags into and out of one window.
type xdnd struct {
	port xdndPort
	win  uint32
	// drop reports the files dragged in.
	drop func(FileDropEvent)

	atoms struct {
		aware, enter, position, status, leave, drop, finished, selection,
		typeList, actionCopy, uriList, targets, atom, prop uint32
	}

	// The drag from another window.
	in struct {
		// source is that window, 0 when no drag is over this one.
		source uint32
		// files is true when it offers text/uri-list.
		files bool
		// entered is true once FileDragEnter was sent.
		entered bool
		// pos is the latest position, for a drop.
		pos image.Point
	}
	// The drag that starts here.
	out xdndDrag
}

// xdndDrag is a drag of files that starts in this window.
type xdndDrag struct {
	// active is true from start until the pointer is released and the
	// target has answered.
	active bool
	// holding is true while the pointer is grabbed.
	holding bool
	// data is the text/uri-list the target asks for.
	data []byte
	// target is the window under the pointer that takes drags, 0 for none.
	target, version uint32
	// accepted is the target's latest answer to a position.
	accepted bool
	// waiting is true between an XdndPosition and its XdndStatus; a newer
	// position waits in queued.
	waiting, queued bool
	qx, qy          int
	qt, lastTime    uint32
	// releasing means the button was released while waiting for a status,
	// dropped that XdndDrop was sent and XdndFinished is awaited.
	releasing, dropped bool
}

// init announces that the window takes drags.
func (x *xdnd) init(port xdndPort, win uint32, drop func(FileDropEvent)) {
	x.port, x.win, x.drop = port, win, drop
	a := &x.atoms
	a.aware = port.dndAtom("XdndAware")
	a.enter = port.dndAtom("XdndEnter")
	a.position = port.dndAtom("XdndPosition")
	a.status = port.dndAtom("XdndStatus")
	a.leave = port.dndAtom("XdndLeave")
	a.drop = port.dndAtom("XdndDrop")
	a.finished = port.dndAtom("XdndFinished")
	a.selection = port.dndAtom("XdndSelection")
	a.typeList = port.dndAtom("XdndTypeList")
	a.actionCopy = port.dndAtom("XdndActionCopy")
	a.uriList = port.dndAtom("text/uri-list")
	a.targets = port.dndAtom("TARGETS")
	a.atom = port.dndAtom("ATOM")
	a.prop = port.dndAtom("GIO_XDND_FILES")
	port.dndSetAtoms(win, a.aware, a.atom, []uint32{xdndVersion})
}

// message handles a client message of 32 bit values. It reports whether
// it was one of the protocol.
func (x *xdnd) message(typ uint32, d [5]uint32) bool {
	a := &x.atoms
	if a.enter == 0 {
		return false
	}
	switch typ {
	case a.enter:
		x.in.source, x.in.entered, x.in.files = d[0], false, false
		types := d[2:]
		if d[1]&1 != 0 {
			// More than three types: they are in a property of the source.
			if l := x.port.dndAtoms(x.in.source, a.typeList); l != nil {
				types = l
			}
		}
		for _, t := range types {
			if t == a.uriList {
				x.in.files = true
			}
		}
	case a.position:
		if d[0] != x.in.source {
			return true
		}
		_, x.in.pos = x.port.dndTranslate(x.win, int(int16(d[2]>>16)), int(int16(d[2])))
		if x.in.files {
			kind := FileDragMove
			if !x.in.entered {
				x.in.entered = true
				kind = FileDragEnter
			}
			x.drop(FileDropEvent{Kind: kind, Position: x.in.pos})
		}
		x.reply(x.in.files, a.status)
	case a.leave:
		if d[0] == x.in.source && x.in.entered {
			x.drop(FileDropEvent{Kind: FileDragLeave})
		}
		x.end()
	case a.drop:
		if d[0] != x.in.source {
			return true
		}
		if !x.in.files {
			x.reply(false, a.finished)
			x.end()
			return true
		}
		// The files are asked for, and arrive as a SelectionNotify.
		x.port.dndConvert(a.selection, a.uriList, a.prop, d[2])
	case a.status, a.finished:
		x.answer(typ, d)
	default:
		return false
	}
	return true
}

// reply sends XdndStatus or XdndFinished to the source.
func (x *xdnd) reply(accept bool, typ uint32) {
	var flags, action uint32
	if accept {
		flags, action = 1, x.atoms.actionCopy
	}
	x.port.dndSend(x.in.source, typ, [5]uint32{x.win, flags, 0, 0, action})
}

func (x *xdnd) end() {
	x.in.source, x.in.files, x.in.entered = 0, false, false
}

// selectionNotify handles the answer to a drop. It reports whether the
// selection was the drag's.
func (x *xdnd) selectionNotify(selection, prop uint32) bool {
	if selection != x.atoms.selection || x.in.source == 0 {
		return false
	}
	var paths []string
	if prop != 0 {
		paths = parseURIList(x.port.dndTake(prop))
	}
	x.reply(len(paths) > 0, x.atoms.finished)
	if len(paths) > 0 {
		x.drop(FileDropEvent{Kind: FileDrop, Position: x.in.pos, Paths: paths})
	} else if x.in.entered {
		// Nothing arrived: the drag is over all the same.
		x.drop(FileDropEvent{Kind: FileDragLeave})
	}
	x.end()
	return true
}

// start starts a drag of the files out of the window, from the button
// that is down.
func (x *xdnd) start(paths []string) error {
	if x.atoms.selection == 0 {
		return ErrFileDragUnsupported
	}
	x.out = xdndDrag{active: true, data: fileURIList(paths)}
	if !x.port.dndGrab(x.atoms.selection) {
		x.out = xdndDrag{}
		return errNoButton
	}
	x.out.holding = true
	return nil
}

// holding reports whether a drag out holds the pointer.
func (x *xdnd) holding() bool { return x.out.holding }

// motion follows the pointer during a drag out.
func (x *xdnd) motion(rx, ry int, t uint32) {
	d := &x.out
	d.lastTime = t
	win, version := x.findTarget(rx, ry)
	if win != d.target {
		if d.target != 0 {
			x.port.dndSend(d.target, x.atoms.leave, [5]uint32{x.win})
		}
		d.target, d.version = win, version
		d.accepted, d.waiting, d.queued = false, false, false
		if win != 0 {
			x.port.dndSend(win, x.atoms.enter, [5]uint32{x.win, version << 24, x.atoms.uriList})
		}
	}
	if d.target == 0 {
		return
	}
	if d.waiting {
		d.queued, d.qx, d.qy, d.qt = true, rx, ry, t
		return
	}
	x.sendPosition(rx, ry, t)
}

func (x *xdnd) sendPosition(rx, ry int, t uint32) {
	x.out.waiting = true
	pos := uint32(uint16(rx))<<16 | uint32(uint16(ry))
	x.port.dndSend(x.out.target, x.atoms.position, [5]uint32{x.win, 0, pos, t, x.atoms.actionCopy})
}

// release ends the drag at the release of the button.
func (x *xdnd) release(t uint32) {
	d := &x.out
	x.ungrab()
	d.lastTime = t
	if d.waiting && !d.accepted {
		// The target has not said yet whether it takes the files.
		d.releasing = true
		return
	}
	x.finishRelease()
}

func (x *xdnd) finishRelease() {
	d := &x.out
	d.releasing = false
	if d.target != 0 && d.accepted {
		d.dropped = true
		x.port.dndSend(d.target, x.atoms.drop, [5]uint32{x.win, 0, d.lastTime})
		return
	}
	x.cancel()
}

func (x *xdnd) ungrab() {
	if x.out.holding {
		x.port.dndUngrab()
		x.out.holding = false
	}
}

// cancel abandons the drag out.
func (x *xdnd) cancel() {
	x.ungrab()
	if x.out.target != 0 {
		x.port.dndSend(x.out.target, x.atoms.leave, [5]uint32{x.win})
	}
	x.out = xdndDrag{}
}

// answer handles XdndStatus and XdndFinished from the target of a drag out.
func (x *xdnd) answer(typ uint32, m [5]uint32) {
	d := &x.out
	if !d.active || m[0] != d.target {
		return
	}
	switch typ {
	case x.atoms.status:
		d.accepted, d.waiting = m[1]&1 != 0, false
		if d.releasing {
			x.finishRelease()
		} else if d.queued {
			d.queued = false
			x.sendPosition(d.qx, d.qy, d.qt)
		}
	case x.atoms.finished:
		if d.dropped {
			x.out = xdndDrag{}
		}
	}
}

// selectionRequest answers the target's request for the files. It reports
// whether the request was for the drag's selection.
func (x *xdnd) selectionRequest(requestor, selection, target, prop, time uint32) bool {
	a := &x.atoms
	if a.selection == 0 || selection != a.selection {
		return false
	}
	// Obsolete requestors name no property.
	dst := prop
	if dst == 0 {
		dst = target
	}
	switch {
	case x.out.active && target == a.targets:
		x.port.dndSetAtoms(requestor, dst, a.atom, []uint32{a.uriList})
	case x.out.active && target == a.uriList:
		x.port.dndSetProperty(requestor, dst, a.uriList, x.out.data)
	default:
		dst = 0
	}
	x.port.dndNotify(requestor, selection, target, dst, time)
	return true
}

// findTarget returns the deepest window under the root coordinates that
// takes drags, and the protocol version it speaks.
func (x *xdnd) findTarget(rx, ry int) (uint32, uint32) {
	var found, version, cur uint32
	for depth := 0; depth < 32; depth++ {
		if cur != 0 {
			if v := x.port.dndAtoms(cur, x.atoms.aware); len(v) > 0 {
				found, version = cur, v[0]
			}
		}
		child, _ := x.port.dndTranslate(cur, rx, ry)
		if child == 0 {
			break
		}
		cur = child
	}
	version = min(version, xdndVersion)
	if version < 3 {
		return 0, 0
	}
	return found, version
}
