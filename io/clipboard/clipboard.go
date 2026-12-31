// SPDX-License-Identifier: Unlicense OR MIT

// Package clipboard reads and writes the system clipboard.
//
// Text is the default. Other formats are named by MIME type: "text/html",
// "image/png", "text/uri-list", or any type of your own. Several
// [WriteCmd] in one frame make one clipboard entry with one format each,
// so a program can offer the same selection as text and as HTML. The
// platform backends that cannot carry other formats (Android, iOS, the
// web and Wayland) keep only the text.
package clipboard

import (
	"io"
	"strings"

	"github.com/Poseidoncode/loaves/io/event"
)

// Text is the MIME type of the DataEvent that carries clipboard text.
const Text = "application/text"

// WriteCmd copies Data to the clipboard as Type. An empty Type, "text/plain"
// and "application/text" all mean text. Commands run in the same frame
// add formats to one entry; a later command replaces an earlier one of the
// same type.
type WriteCmd struct {
	Type string
	Data io.ReadCloser
}

// ReadCmd requests the clipboard, delivered to the handler through an
// [io/transfer.DataEvent].
type ReadCmd struct {
	Tag event.Tag
	// Type is the format wanted. Empty means text, which arrives as
	// [Text]. For another format the event has the same Type, and its data
	// is empty when the clipboard holds none.
	Type string
}

func (WriteCmd) ImplementsCommand() {}
func (ReadCmd) ImplementsCommand()  {}

// Kind returns the canonical name of a clipboard format: [Text] for the
// names of text, and typ without parameters (";charset=...") in lower case
// otherwise.
func Kind(typ string) string {
	if i := strings.IndexByte(typ, ';'); i >= 0 {
		typ = typ[:i]
	}
	typ = strings.ToLower(strings.TrimSpace(typ))
	switch typ {
	case "", "text/plain", "application/text":
		return Text
	}
	return typ
}

// Item is one format of the clipboard entry to write.
type Item struct {
	Type string
	Data []byte
}
