// SPDX-License-Identifier: Unlicense OR MIT

package gpu

import (
	"image"
	"testing"
	"unsafe"

	"github.com/Poseidoncode/loaves/internal/ops"
)

// TestOpKeyHasNoPadding checks that opKey is plain memory, which Go hashes
// in one step, where a float field or a gap between fields would make it
// hash field by field.
func TestOpKeyHasNoPadding(t *testing.T) {
	var k opKey
	want := 8*unsafe.Sizeof(k.sx) + unsafe.Sizeof(image.Point{}) + unsafe.Sizeof(ops.Key{})
	if got := unsafe.Sizeof(k); got != want {
		t.Errorf("opKey is %d bytes, its fields add up to %d: it has padding", got, want)
	}
}

func TestVertKeyHasNoPadding(t *testing.T) {
	var k vertKey
	want := unsafe.Sizeof(k.commands) + unsafe.Sizeof(k.n) + unsafe.Sizeof(k.tr) + 2*unsafe.Sizeof(k.strokeWidth)
	if got := unsafe.Sizeof(k); got != want {
		t.Errorf("vertKey is %d bytes, its fields add up to %d: it has padding", got, want)
	}
}
