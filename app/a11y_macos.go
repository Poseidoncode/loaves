// SPDX-License-Identifier: Unlicense OR MIT

//go:build darwin && !ios && gioa11ymac

package app

/*
#cgo CFLAGS: -Werror -fobjc-arc -x objective-c
#cgo LDFLAGS: -framework AppKit

#include <stdint.h>
#include <stdlib.h>
#include <CoreFoundation/CoreFoundation.h>

typedef struct {
	uint64_t id, parent;
	int role;
	const char *label;
	const char *value;
	double x, y, w, h; // in the view's points, from the top left
	int flags;
} gio_a11yNode;

enum {
	GIO_A11Y_FOCUSABLE = 1,
	GIO_A11Y_SELECTED = 2,
	GIO_A11Y_DISABLED = 4,
};

__attribute__ ((visibility ("hidden"))) void gio_a11yUpdate(CFTypeRef viewRef, uintptr_t handle, gio_a11yNode *nodes, int n, uint64_t root, uint64_t focus, int focusChanged);
__attribute__ ((visibility ("hidden"))) int gio_a11yVoiceOverOn(void);
__attribute__ ((visibility ("hidden"))) void gio_a11yClear(CFTypeRef viewRef);
*/
import "C"

import (
	"runtime/cgo"
	"sync/atomic"
	"time"
	"unsafe"

	"github.com/Poseidoncode/loaves/internal/env"
	"github.com/Poseidoncode/loaves/io/input"
)

// The NSAccessibility bridge mirrors a window's semantic tree as
// NSAccessibilityElement objects under its view, where VoiceOver reads
// them. It is built only with the gioa11ymac tag until it has been tried
// on a Mac.

type macBridge struct {
	w      *Window
	view   C.CFTypeRef
	handle cgo.Handle
	on     atomic.Bool
	last   time.Time
	focus  input.SemanticID
}

func newA11yBridge(w *Window) a11yBridge {
	d, ok := w.driver.(*window)
	if !ok {
		return nil
	}
	b := &macBridge{w: w, view: d.view}
	b.handle = cgo.NewHandle(b)
	return b
}

// active checks every few seconds whether VoiceOver runs.
func (b *macBridge) active() bool {
	if now := time.Now(); now.Sub(b.last) > 3*time.Second {
		b.last = now
		b.on.Store(env.Get("ACCESSIBILITY") == "1" || C.gio_a11yVoiceOverOn() != 0)
	}
	return b.on.Load()
}

func (b *macBridge) close() {
	view := b.view
	runOnMain(func() { C.gio_a11yClear(view) })
	b.handle.Delete()
}

var macRoles = map[a11yRole]C.int{roleGroup: 0, roleLabel: 1, roleButton: 2, roleCheckBox: 3, roleEditor: 4, roleRadioButton: 5, roleSwitch: 6, roleSlider: 7, roleChart: 8}

func (b *macBridge) update(t *a11yTree) {
	scale := 1.0
	if d, ok := b.w.driver.(*window); ok && d.scale > 0 {
		scale = float64(d.scale)
	}
	n := len(t.Order)
	if n == 0 {
		return
	}
	nodes := (*[1 << 20]C.gio_a11yNode)(C.malloc(C.size_t(n) * C.size_t(unsafe.Sizeof(C.gio_a11yNode{}))))[:n:n]
	var strs []*C.char
	cstr := func(s string) *C.char {
		c := C.CString(s)
		strs = append(strs, c)
		return c
	}
	for i, id := range t.Order {
		nd := t.Nodes[id]
		value := nd.Description()
		if nd.Role() == roleEditor {
			value = nd.Text
		}
		flags := C.int(0)
		if nd.Focusable {
			flags |= C.GIO_A11Y_FOCUSABLE
		}
		if nd.Desc.Selected {
			flags |= C.GIO_A11Y_SELECTED
		}
		if nd.Desc.Disabled {
			flags |= C.GIO_A11Y_DISABLED
		}
		r := nd.Desc.Bounds
		label := nd.Name()
		if id == t.Root {
			label = t.Title
		}
		nodes[i] = C.gio_a11yNode{
			id: C.uint64_t(id), parent: C.uint64_t(nd.Parent),
			role: macRoles[nd.Role()], label: cstr(label), value: cstr(value),
			x: C.double(float64(r.Min.X) / scale), y: C.double(float64(r.Min.Y) / scale),
			w: C.double(float64(r.Dx()) / scale), h: C.double(float64(r.Dy()) / scale),
			flags: flags,
		}
	}
	focusChanged := C.int(0)
	if t.Focus != b.focus {
		b.focus = t.Focus
		focusChanged = 1
	}
	view, h := b.view, C.uintptr_t(b.handle)
	runOnMain(func() {
		C.gio_a11yUpdate(view, h, &nodes[0], C.int(n), C.uint64_t(t.Root), C.uint64_t(t.Focus), focusChanged)
		for _, s := range strs {
			C.free(unsafe.Pointer(s))
		}
		C.free(unsafe.Pointer(&nodes[0]))
	})
}

//export gio_a11yPress
func gio_a11yPress(h C.uintptr_t, id C.uint64_t) {
	cgo.Handle(h).Value().(*macBridge).w.a11yClick(input.SemanticID(id))
}
