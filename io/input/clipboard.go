// SPDX-License-Identifier: Unlicense OR MIT

package input

import (
	"io"
	"slices"

	"github.com/Poseidoncode/loaves/io/clipboard"
	"github.com/Poseidoncode/loaves/io/event"
	"github.com/Poseidoncode/loaves/io/transfer"
)

// clipboardState contains the state for clipboard event routing.
type clipboardState struct {
	receivers []clipboardReceiver
}

// clipboardReceiver is a handler waiting for the clipboard in one format.
type clipboardReceiver struct {
	tag event.Tag
	typ string
}

type clipboardQueue struct {
	// requested avoids reading the clipboard every frame while waiting.
	requested []string
	// items are the formats written since the window last asked.
	items []clipboard.Item
}

// WriteClipboard returns the most recent text to be copied to the
// clipboard, or the last format written when there is no text, if any.
func (q *clipboardQueue) WriteClipboard() (mime string, content []byte, ok bool) {
	items := q.WriteClipboardItems()
	if len(items) == 0 {
		return "", nil, false
	}
	for _, it := range items {
		if clipboard.Kind(it.Type) == clipboard.Text {
			return it.Type, it.Data, true
		}
	}
	last := items[len(items)-1]
	return last.Type, last.Data, true
}

// WriteClipboardItems returns every format to be copied to the clipboard
// as one entry, if any.
func (q *clipboardQueue) WriteClipboardItems() []clipboard.Item {
	items := q.items
	q.items = nil
	return items
}

// ClipboardRequested reports if any new handler is waiting
// to read the clipboard.
func (q *clipboardQueue) ClipboardRequested(state clipboardState) bool {
	return len(q.ClipboardReads(state)) > 0
}

// ClipboardReads returns the formats handlers have started waiting for
// since the last call.
func (q *clipboardQueue) ClipboardReads(state clipboardState) []string {
	reads := q.requested
	q.requested = nil
	if len(state.receivers) == 0 {
		return nil
	}
	return reads
}

func (q *clipboardQueue) Push(state clipboardState, e event.Event) (clipboardState, []taggedEvent) {
	var evts []taggedEvent
	typ := clipboard.Text
	if de, ok := e.(transfer.DataEvent); ok {
		typ = clipboard.Kind(de.Type)
	}
	var rest []clipboardReceiver
	for _, r := range state.receivers {
		if r.typ != typ {
			rest = append(rest, r)
			continue
		}
		evts = append(evts, taggedEvent{tag: r.tag, event: e})
	}
	state.receivers = rest
	return state, evts
}

func (q *clipboardQueue) ProcessWriteClipboard(req clipboard.WriteCmd) {
	defer req.Data.Close()
	content, err := io.ReadAll(req.Data)
	if err != nil {
		return
	}
	if content == nil {
		content = []byte{}
	}
	typ := clipboard.Kind(req.Type)
	for i, it := range q.items {
		if clipboard.Kind(it.Type) == typ {
			q.items[i] = clipboard.Item{Type: req.Type, Data: content}
			return
		}
	}
	q.items = append(q.items, clipboard.Item{Type: req.Type, Data: content})
}

func (q *clipboardQueue) ProcessReadClipboard(state clipboardState, cmd clipboard.ReadCmd) clipboardState {
	r := clipboardReceiver{tag: cmd.Tag, typ: clipboard.Kind(cmd.Type)}
	if slices.Contains(state.receivers, r) {
		return state
	}
	n := len(state.receivers)
	state.receivers = append(state.receivers[:n:n], r)
	if !slices.Contains(q.requested, r.typ) {
		q.requested = append(q.requested, r.typ)
	}
	return state
}
