// SPDX-License-Identifier: Unlicense OR MIT

package app

import "image"

// FileDropKind tells which part of a drag of files from the operating
// system, a file manager for example, a [FileDropEvent] reports.
type FileDropKind uint8

const (
	// FileDragEnter is sent when files are dragged into the window. Paths
	// lists them.
	FileDragEnter FileDropKind = iota
	// FileDragMove is sent as the files move over the window. Paths is
	// empty; use the list from FileDragEnter.
	FileDragMove
	// FileDragLeave is sent when the files leave the window or the drag is
	// cancelled.
	FileDragLeave
	// FileDrop is sent when the files are dropped. Paths lists them.
	FileDrop
)

func (k FileDropKind) String() string {
	switch k {
	case FileDragEnter:
		return "FileDragEnter"
	case FileDragMove:
		return "FileDragMove"
	case FileDragLeave:
		return "FileDragLeave"
	case FileDrop:
		return "FileDrop"
	}
	return "FileDropKind(?)"
}

// FileDropEvent reports files dragged from the operating system onto the
// window. Like [FrameEvent], it is delivered by [Window.Event]; the drag
// events arrive in order, and consecutive FileDragMove events are merged.
//
// A program that does not handle it can ignore it. The window accepts
// every drag of files, so the pointer shows the "copy" cursor over the
// whole window; a program decides on FileDrop where to use the files.
//
// FileDropEvent is supported on macOS and Windows. Windows reports only
// FileDrop, since the system does not tell the window about the drag
// before the drop.
type FileDropEvent struct {
	Kind FileDropKind
	// Position is where the pointer is, in pixels from the top left of the
	// area the program draws in, the same coordinates as pointer events.
	// It is zero for FileDragLeave.
	Position image.Point
	// Paths are absolute file or folder paths. Set for FileDragEnter and
	// FileDrop.
	Paths []string
}

func (FileDropEvent) ImplementsEvent() {}

// addFileDrop queues e. A FileDragMove that follows another one replaces
// it, so a slow program does not fall behind a fast pointer.
func addFileDrop(q []FileDropEvent, e FileDropEvent) []FileDropEvent {
	if n := len(q); n > 0 && e.Kind == FileDragMove && q[n-1].Kind == FileDragMove {
		q[n-1] = e
		return q
	}
	return append(q, e)
}
