// SPDX-License-Identifier: Unlicense OR MIT

//go:build js

package app

import (
	"bytes"
	"io"
	"strings"
	"syscall/js"

	"github.com/Poseidoncode/loaves/io/clipboard"
	"github.com/Poseidoncode/loaves/io/transfer"
)

// webFormat marks the types a browser carries only between web pages and
// the programs that know them.
const webFormat = "web "

func (w *window) ReadClipboard() {
	if w.clipboard.IsUndefined() {
		return
	}
	if w.clipboard.Get("readText").Truthy() {
		w.clipboard.Call("readText").Call("then", w.clipboardCallback)
	}
}

// ReadClipboardType asks the browser for one format. A browser that
// refuses, or has no such format, is answered with no data.
func (w *window) ReadClipboardType(typ string) {
	kind := clipboard.Kind(typ)
	if kind == clipboard.Text {
		w.ReadClipboard()
		return
	}
	deliver := func(data []byte) {
		w.processEvent(transfer.DataEvent{
			Type: typ,
			Open: func() io.ReadCloser {
				return io.NopCloser(bytes.NewReader(data))
			},
		})
	}
	missing := func() { deliver(nil) }
	if w.clipboard.IsUndefined() || !w.clipboard.Get("read").Truthy() {
		missing()
		return
	}
	then(w.clipboard.Call("read"), func(items js.Value) {
		for i := range items.Length() {
			item := items.Index(i)
			types := item.Get("types")
			for j := range types.Length() {
				t := types.Index(j).String()
				if clipboard.Kind(strings.TrimPrefix(t, webFormat)) != kind {
					continue
				}
				then(item.Call("getType", t), func(blob js.Value) {
					then(blob.Call("arrayBuffer"), func(buf js.Value) {
						a := js.Global().Get("Uint8Array").New(buf)
						data := make([]byte, a.Length())
						js.CopyBytesToGo(data, a)
						deliver(data)
					}, missing)
				}, missing)
				return
			}
		}
		missing()
	}, missing)
}

func (w *window) WriteClipboard(mime string, s []byte) {
	if w.clipboard.IsUndefined() {
		return
	}
	if w.clipboard.Get("writeText").IsUndefined() {
		return
	}
	w.clipboard.Call("writeText", string(s))
}

// WriteClipboardItems offers every item in its own format, as far as the
// browser takes it.
func (w *window) WriteClipboardItems(items []clipboard.Item) {
	if w.clipboard.IsUndefined() {
		return
	}
	writeText := func() {
		for _, it := range items {
			if clipboard.Kind(it.Type) == clipboard.Text {
				w.WriteClipboard(it.Type, it.Data)
			}
		}
	}
	item := js.Global().Get("ClipboardItem")
	if !item.Truthy() || !w.clipboard.Get("write").Truthy() {
		writeText()
		return
	}
	formats := js.Global().Get("Object").New()
	n := 0
	for _, it := range items {
		mime := clipboard.Kind(it.Type)
		key := mime
		switch mime {
		case clipboard.Text:
			mime, key = "text/plain", "text/plain"
		case "text/html", "image/png":
		default:
			key = webFormat + mime
		}
		if item.Get("supports").Truthy() && !item.Call("supports", key).Bool() {
			continue
		}
		data := js.Global().Get("Uint8Array").New(len(it.Data))
		js.CopyBytesToJS(data, it.Data)
		formats.Set(key, js.Global().Get("Blob").New([]any{data}, map[string]any{"type": mime}))
		n++
	}
	if n == 0 {
		writeText()
		return
	}
	// A browser that rejects one format rejects them all: keep the text.
	then(w.clipboard.Call("write", []any{item.New(formats)}), func(js.Value) {}, writeText)
}

// then calls ok with the value of a promise, or fail if it is rejected.
func then(promise js.Value, ok func(js.Value), fail func()) {
	var onOK, onFail js.Func
	release := func() {
		onOK.Release()
		onFail.Release()
	}
	onOK = js.FuncOf(func(_ js.Value, args []js.Value) any {
		release()
		ok(args[0])
		return nil
	})
	onFail = js.FuncOf(func(js.Value, []js.Value) any {
		release()
		fail()
		return nil
	})
	promise.Call("then", onOK, onFail)
}
