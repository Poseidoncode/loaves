// SPDX-License-Identifier: Unlicense OR MIT

package app

import (
	"errors"
	"net/url"
	"strings"

	"github.com/Poseidoncode/loaves/io/pointer"
)

// ErrFileDragUnsupported is returned by [Window.DragFiles] where a window
// cannot drag files out to other programs: Windows, Android, iOS and the
// web, and a Wayland compositor without drag and drop.
var ErrFileDragUnsupported = errors.New("app: dragging files out of the window is not supported here")

// errNoButton is returned when no mouse button is down: the system starts
// a drag from a press.
var errNoButton = errors.New("app: no mouse button is down to start a drag")

// fileDragger is implemented by the drivers that can start a drag of files.
type fileDragger interface {
	DragFiles(paths []string) error
}

// DragFiles starts dragging the files at paths, absolute paths of existing
// files or folders, out of the window: the user carries them to a file
// manager or another program, which copies them. It is the other half of
// [FileDropEvent].
//
// Call it while a mouse button is down, for example when a drag gesture on
// a widget has moved a few pixels: the system starts a drag from that
// press. The system then owns the pointer until the drop, so widgets get a
// [pointer.Cancel] for the gesture and no release. A drag out reports no
// result: the program does not learn where the files were dropped.
//
// On X11 the drag ends with the button, and Escape abandons it.
//
// DragFiles is supported on macOS, on X11 by the XDND protocol and on
// Wayland. Elsewhere it returns [ErrFileDragUnsupported]. It is also an
// error to call it with no mouse button down.
func (w *Window) DragFiles(paths []string) error {
	if len(paths) == 0 {
		return nil
	}
	err := ErrFileDragUnsupported
	w.Run(func() {
		d, ok := w.driver.(fileDragger)
		if !ok {
			return
		}
		if err = d.DragFiles(paths); err == nil {
			// The system takes the pointer: widgets get no release.
			w.processEvent(pointer.Event{Kind: pointer.Cancel})
		}
	})
	return err
}

// fileURIList returns the paths as a text/uri-list, one file: URI per line.
func fileURIList(paths []string) []byte {
	var b strings.Builder
	for _, p := range paths {
		u := url.URL{Scheme: "file", Path: p}
		b.WriteString(u.String())
		b.WriteString("\r\n")
	}
	return []byte(b.String())
}
