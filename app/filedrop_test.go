// SPDX-License-Identifier: Unlicense OR MIT

package app

import (
	"image"
	"reflect"
	"testing"
)

func nextDrop(t *testing.T, w *Window) (FileDropEvent, bool) {
	t.Helper()
	e, ok := w.nextEvent()
	if !ok {
		return FileDropEvent{}, false
	}
	d, isDrop := e.(FileDropEvent)
	if !isDrop {
		t.Fatalf("got %T, want FileDropEvent", e)
	}
	return d, true
}

func TestFileDropOrderAndMerge(t *testing.T) {
	w := new(Window)
	files := []string{"/tmp/a.txt", "/tmp/b dir"}
	w.processEvent(FileDropEvent{Kind: FileDragEnter, Position: image.Pt(5, 5), Paths: files})
	for i := 1; i <= 4; i++ {
		w.processEvent(FileDropEvent{Kind: FileDragMove, Position: image.Pt(5*i, 7*i)})
	}
	w.processEvent(FileDropEvent{Kind: FileDrop, Position: image.Pt(40, 50), Paths: files})

	want := []FileDropEvent{
		{Kind: FileDragEnter, Position: image.Pt(5, 5), Paths: files},
		{Kind: FileDragMove, Position: image.Pt(20, 28)}, // the four moves became the last one
		{Kind: FileDrop, Position: image.Pt(40, 50), Paths: files},
	}
	for i, we := range want {
		got, ok := nextDrop(t, w)
		if !ok {
			t.Fatalf("event %d: queue is empty, want %v", i, we.Kind)
		}
		if !reflect.DeepEqual(got, we) {
			t.Errorf("event %d: got %+v, want %+v", i, got, we)
		}
	}
	if _, ok := nextDrop(t, w); ok {
		t.Error("queue should be empty")
	}
}

func TestFileDropKeepsMovesApart(t *testing.T) {
	// A move after a leave and a new enter is a new drag: it must not
	// replace an earlier move.
	w := new(Window)
	w.processEvent(FileDropEvent{Kind: FileDragMove, Position: image.Pt(1, 1)})
	w.processEvent(FileDropEvent{Kind: FileDragLeave})
	w.processEvent(FileDropEvent{Kind: FileDragMove, Position: image.Pt(2, 2)})
	var kinds []FileDropKind
	for {
		e, ok := nextDrop(t, w)
		if !ok {
			break
		}
		kinds = append(kinds, e.Kind)
	}
	want := []FileDropKind{FileDragMove, FileDragLeave, FileDragMove}
	if !reflect.DeepEqual(kinds, want) {
		t.Errorf("got %v, want %v", kinds, want)
	}
}

func TestFileDropPositionBelowDecorations(t *testing.T) {
	w := new(Window)
	w.lastFrame.off = image.Pt(0, 30)
	w.processEvent(FileDropEvent{Kind: FileDrop, Position: image.Pt(10, 100), Paths: []string{"/x"}})
	got, _ := nextDrop(t, w)
	if want := image.Pt(10, 70); got.Position != want {
		t.Errorf("position %v, want %v (window position minus the title bar)", got.Position, want)
	}
}

func TestParseURIList(t *testing.T) {
	in := "# a comment\r\nfile:///home/ada/a%20b.txt\r\nfile://localhost/tmp/%E6%AA%94%E6%A1%88\r\n" +
		"http://example.com/x\r\nfile://other-host/etc/passwd\r\n\r\nfile:///srv/dir/\r\n"
	want := []string{"/home/ada/a b.txt", "/tmp/檔案", "/srv/dir/"}
	if got := parseURIList([]byte(in)); !reflect.DeepEqual(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
	if got := parseURIList(nil); got != nil {
		t.Errorf("empty list gave %q", got)
	}
}
