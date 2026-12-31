// SPDX-License-Identifier: Unlicense OR MIT

package input

import (
	"io"
	"strings"
	"testing"

	"github.com/Poseidoncode/loaves/io/clipboard"
	"github.com/Poseidoncode/loaves/io/transfer"
	"github.com/Poseidoncode/loaves/op"
)

func TestClipboardDuplicateEvent(t *testing.T) {
	ops, r, handlers := new(op.Ops), new(Router), make([]int, 2)

	// Both must receive the event once.
	r.Source().Execute(clipboard.ReadCmd{Tag: &handlers[0]})
	r.Source().Execute(clipboard.ReadCmd{Tag: &handlers[1]})

	event := transfer.DataEvent{
		Type: "application/text",
		Open: func() io.ReadCloser {
			return io.NopCloser(strings.NewReader("Test"))
		},
	}
	r.Queue(event)
	for i := range handlers {
		f := transfer.TargetFilter{Target: &handlers[i], Type: "application/text"}
		assertEventTypeSequence(t, events(r, -1, f), transfer.DataEvent{})
	}
	assertClipboardReadCmd(t, r, 0)

	r.Source().Execute(clipboard.ReadCmd{Tag: &handlers[0]})

	r.Frame(ops)
	// No ClipboardEvent sent
	assertClipboardReadCmd(t, r, 1)
	for i := range handlers {
		f := transfer.TargetFilter{Target: &handlers[i]}
		assertEventTypeSequence(t, events(r, -1, f))
	}
}

func TestQueueProcessReadClipboard(t *testing.T) {
	ops, r, handler := new(op.Ops), new(Router), make([]int, 2)

	// Request read
	r.Source().Execute(clipboard.ReadCmd{Tag: &handler[0]})

	assertClipboardReadCmd(t, r, 1)
	ops.Reset()

	for range 3 {
		// No ReadCmd
		// One receiver must still wait for response

		r.Frame(ops)
		assertClipboardReadDuplicated(t, r, 1)
	}

	// Send the clipboard event
	event := transfer.DataEvent{
		Type: "application/text",
		Open: func() io.ReadCloser {
			return io.NopCloser(strings.NewReader("Text 2"))
		},
	}
	r.Queue(event)
	assertEventTypeSequence(t, events(r, -1, transfer.TargetFilter{Target: &handler[0], Type: "application/text"}), transfer.DataEvent{})
	assertClipboardReadCmd(t, r, 0)
}

func TestQueueProcessWriteClipboard(t *testing.T) {
	r := new(Router)

	const mime = "application/text"
	r.Source().Execute(clipboard.WriteCmd{Type: mime, Data: io.NopCloser(strings.NewReader("Write 1"))})

	assertClipboardWriteCmd(t, r, mime, "Write 1")
	assertClipboardWriteCmd(t, r, "", "")

	r.Source().Execute(clipboard.WriteCmd{Type: mime, Data: io.NopCloser(strings.NewReader("Write 2"))})

	assertClipboardReadCmd(t, r, 0)
	assertClipboardWriteCmd(t, r, mime, "Write 2")
}

func assertClipboardReadCmd(t *testing.T, router *Router, expected int) {
	t.Helper()
	if got := len(router.state().receivers); got != expected {
		t.Errorf("unexpected %d receivers, got %d", expected, got)
	}
	if router.ClipboardRequested() != (expected > 0) {
		t.Error("missing requests")
	}
}

func assertClipboardReadDuplicated(t *testing.T, router *Router, expected int) {
	t.Helper()
	if len(router.state().receivers) != expected {
		t.Error("receivers removed")
	}
	if router.ClipboardRequested() != false {
		t.Error("duplicated requests")
	}
}

func assertClipboardWriteCmd(t *testing.T, router *Router, mimeExp, expected string) {
	t.Helper()
	if (len(router.cqueue.items) > 0) != (expected != "") {
		t.Error("text not defined")
	}
	mime, text, ok := router.cqueue.WriteClipboard()
	if ok != (expected != "") {
		t.Error("duplicated requests")
	}
	if string(mime) != mimeExp {
		t.Errorf("got MIME type %s, expected %s", mime, mimeExp)
	}
	if string(text) != expected {
		t.Errorf("got text %s, expected %s", text, expected)
	}
}

func TestClipboardWriteSeveralFormats(t *testing.T) {
	r := new(Router)
	w := func(typ, s string) {
		r.Source().Execute(clipboard.WriteCmd{Type: typ, Data: io.NopCloser(strings.NewReader(s))})
	}
	w("text/plain", "hello")
	w("text/html", "<b>hello</b>")
	w("application/text", "hello again") // same kind as the first: replaces it
	items := r.WriteClipboardItems()
	if len(items) != 2 {
		t.Fatalf("got %d items, want 2: %v", len(items), items)
	}
	if string(items[0].Data) != "hello again" || clipboard.Kind(items[0].Type) != clipboard.Text {
		t.Errorf("text item: %+v", items[0])
	}
	if items[1].Type != "text/html" || string(items[1].Data) != "<b>hello</b>" {
		t.Errorf("html item: %+v", items[1])
	}
	if got := r.WriteClipboardItems(); len(got) != 0 {
		t.Errorf("items delivered twice: %v", got)
	}
}

func TestClipboardReadByFormat(t *testing.T) {
	ops, r := new(op.Ops), new(Router)
	var text, html, png int
	r.Source().Execute(clipboard.ReadCmd{Tag: &text})
	r.Source().Execute(clipboard.ReadCmd{Tag: &html, Type: "text/html"})
	r.Source().Execute(clipboard.ReadCmd{Tag: &png, Type: "image/png"})
	reads := r.ClipboardReads()
	if len(reads) != 3 {
		t.Fatalf("reads = %v, want text, html and png", reads)
	}
	data := func(typ string) transfer.DataEvent {
		return transfer.DataEvent{Type: typ, Open: func() io.ReadCloser { return io.NopCloser(strings.NewReader("x")) }}
	}
	r.Queue(data("text/html"))
	// Only the html handler hears it.
	assertEventTypeSequence(t, events(r, -1, transfer.TargetFilter{Target: &html, Type: "text/html"}), transfer.DataEvent{})
	assertEventTypeSequence(t, events(r, -1, transfer.TargetFilter{Target: &text, Type: "application/text"}))
	assertEventTypeSequence(t, events(r, -1, transfer.TargetFilter{Target: &png, Type: "image/png"}))
	r.Frame(ops)
	if got := len(r.state().receivers); got != 2 {
		t.Errorf("%d receivers left, want 2 (text and png)", got)
	}
}
