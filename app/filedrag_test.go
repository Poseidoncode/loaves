// SPDX-License-Identifier: Unlicense OR MIT

package app

import (
	"reflect"
	"testing"
)

func TestFileURIListRoundTrip(t *testing.T) {
	paths := []string{"/tmp/a.png", "/tmp/with space/b c.txt", "/tmp/日本語.md", "/tmp/100%/x#y"}
	got := parseURIList(fileURIList(paths))
	if !reflect.DeepEqual(got, paths) {
		t.Fatalf("round trip\n got %q\nwant %q", got, paths)
	}
}

func TestDragFilesUnsupportedWithoutDriver(t *testing.T) {
	w := new(Window)
	if err := w.DragFiles([]string{"/x"}); err != ErrFileDragUnsupported {
		t.Fatalf("got %v, want ErrFileDragUnsupported", err)
	}
	if err := w.DragFiles(nil); err != nil {
		t.Fatalf("no files: got %v, want nil", err)
	}
}
