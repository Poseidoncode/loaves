// SPDX-License-Identifier: Unlicense OR MIT

//go:build ((linux && !android) || freebsd || openbsd) && !nox11

package app

/*
#cgo freebsd openbsd LDFLAGS: -lXi
#cgo linux pkg-config: xi

#include <stdlib.h>
#include <string.h>
#include <X11/Xlib.h>
#include <X11/extensions/XInput2.h>

// gio_xi_init returns the input extension's opcode, or 0 when the server
// lacks version 2.2 of it.
static int gio_xi_init(Display *d) {
	int opcode, ev, err;
	if (!XQueryExtension(d, "XInputExtension", &opcode, &ev, &err)) {
		return 0;
	}
	int major = 2, minor = 2;
	if (XIQueryVersion(d, &major, &minor) != Success) {
		return 0;
	}
	return opcode;
}

// gio_xi_select asks for the motion and buttons of the given devices on
// w, and for device changes on the root window.
static void gio_xi_select(Display *d, Window w, int *ids, int n) {
	unsigned char bits[XIMaskLen(XI_LASTEVENT)];
	XIEventMask masks[n > 0 ? n : 1];
	for (int i = 0; i < n; i++) {
		unsigned char *m = calloc(1, sizeof(bits));
		XISetMask(m, XI_Motion);
		XISetMask(m, XI_ButtonPress);
		XISetMask(m, XI_ButtonRelease);
		masks[i].deviceid = ids[i];
		masks[i].mask_len = sizeof(bits);
		masks[i].mask = m;
	}
	if (n > 0) {
		XISelectEvents(d, w, masks, n);
	}
	for (int i = 0; i < n; i++) {
		free(masks[i].mask);
	}
	memset(bits, 0, sizeof(bits));
	XISetMask(bits, XI_HierarchyChanged);
	XIEventMask root = {XIAllDevices, sizeof(bits), bits};
	XISelectEvents(d, DefaultRootWindow(d), &root, 1);
}

// gio_xi_event returns the input extension event in ev, or NULL; free it
// with XFreeEventData.
static XIEvent *gio_xi_event(Display *d, XEvent *ev, int opcode) {
	XGenericEventCookie *c = &ev->xcookie;
	if (c->type != GenericEvent || c->extension != opcode || !XGetEventData(d, c)) {
		return NULL;
	}
	return c->data;
}

static void gio_xi_free(Display *d, XEvent *ev) {
	XFreeEventData(d, &ev->xcookie);
}

// gio_xi_valuator sets *v to valuator n of e and returns 1, or returns 0
// when the event doesn't carry it.
static int gio_xi_valuator(XIDeviceEvent *e, int n, double *v) {
	if (n < 0 || n >= e->valuators.mask_len * 8 || !XIMaskIsSet(e->valuators.mask, n)) {
		return 0;
	}
	int k = 0;
	for (int i = 0; i < n; i++) {
		if (XIMaskIsSet(e->valuators.mask, i)) {
			k++;
		}
	}
	*v = e->valuators.values[k];
	return 1;
}

static XIAnyClassInfo *gio_xi_class(XIDeviceInfo *d, int i) { return d->classes[i]; }
static XIDeviceInfo *gio_xi_device(XIDeviceInfo *d, int i) { return &d[i]; }
*/
import "C"

import (
	"strings"
	"time"
	"unsafe"

	"github.com/Poseidoncode/loaves/f32"
	"github.com/Poseidoncode/loaves/io/pointer"
)

// x11Pens reads pens through the X input extension (XInput 2.2), which
// carries pressure and tilt as valuators of the pen's own device. The
// same movements also arrive as core pointer events, which are dropped
// while a pen moves.
type x11Pens struct {
	opcode C.int
	pens   map[C.int]*x11Pen
	// last is the server time of the latest pen event; core events with
	// that time come from the pen.
	last C.Time
}

// x11Pen is one pen or eraser device and where its readings are.
type x11Pen struct {
	tool                   penTool
	pressure, tiltX, tiltY valuator
	rotation               valuator
}

// valuator is one axis of a device: its number and range, or -1.
type valuator struct {
	n        int
	min, max float64
}

// norm maps v to 0..1 over the valuator's range.
func (v valuator) norm(x float64) float32 {
	if v.max <= v.min {
		return 0
	}
	return float32((x - v.min) / (v.max - v.min))
}

// degrees maps a tilt reading to degrees. Drivers report tilt either in
// degrees (libinput) or in Wacom units of about ±64 for ±60°; a range
// wider than ±90 is taken as the latter.
func (v valuator) degrees(x float64) float32 {
	if m := max(-v.min, v.max); m > 90 {
		return float32(x / m * 60)
	}
	return float32(x)
}

// initPens starts pen input, if the server has XInput 2.2.
func (w *x11Window) initPens() {
	op := C.gio_xi_init(w.x)
	if op == 0 {
		return
	}
	w.pens.opcode = op
	w.findPens()
}

// findPens looks for the devices that report pressure and asks for their
// events.
func (w *x11Window) findPens() {
	pressure := w.atom("Abs Pressure", true)
	tiltX := w.atom("Abs Tilt X", true)
	tiltY := w.atom("Abs Tilt Y", true)
	wheel := w.atom("Abs Wheel", true)
	var n C.int
	infos := C.XIQueryDevice(w.x, C.XIAllDevices, &n)
	if infos == nil {
		return
	}
	defer C.XIFreeDeviceInfo(infos)
	pens := make(map[C.int]*x11Pen)
	var ids []C.int
	for i := 0; i < int(n); i++ {
		d := C.gio_xi_device(infos, C.int(i))
		if d.use != C.XISlavePointer {
			continue
		}
		p := &x11Pen{pressure: valuator{n: -1}, tiltX: valuator{n: -1}, tiltY: valuator{n: -1}, rotation: valuator{n: -1}}
		for c := 0; c < int(d.num_classes); c++ {
			cl := C.gio_xi_class(d, C.int(c))
			if cl._type != C.XIValuatorClass {
				continue
			}
			vc := (*C.XIValuatorClassInfo)(unsafe.Pointer(cl))
			v := valuator{n: int(vc.number), min: float64(vc.min), max: float64(vc.max)}
			switch vc.label {
			case 0:
			case pressure:
				p.pressure = v
			case tiltX:
				p.tiltX = v
			case tiltY:
				p.tiltY = v
			case wheel:
				p.rotation = v
			}
		}
		if p.pressure.n < 0 {
			continue
		}
		p.tool.eraser = strings.Contains(strings.ToLower(C.GoString(d.name)), "eraser")
		if old, ok := w.pens.pens[d.deviceid]; ok {
			p.tool = old.tool
		}
		pens[d.deviceid] = p
		ids = append(ids, d.deviceid)
	}
	w.pens.pens = pens
	var idp *C.int
	if len(ids) > 0 {
		idp = (*C.int)(C.malloc(C.size_t(len(ids)) * C.size_t(unsafe.Sizeof(C.int(0)))))
		defer C.free(unsafe.Pointer(idp))
		copy(unsafe.Slice(idp, len(ids)), ids)
	}
	C.gio_xi_select(w.x, w.xw, idp, C.int(len(ids)))
}

// penEvent handles an event of the input extension and reports whether
// it was one.
func (w *x11Window) penEvent(xev *C.XEvent) bool {
	if w.pens.opcode == 0 {
		return false
	}
	ev := C.gio_xi_event(w.x, xev, w.pens.opcode)
	if ev == nil {
		return false
	}
	defer C.gio_xi_free(w.x, xev)
	if ev.evtype == C.XI_HierarchyChanged {
		w.findPens()
		return true
	}
	de := (*C.XIDeviceEvent)(unsafe.Pointer(ev))
	p, ok := w.pens.pens[de.deviceid]
	if !ok {
		return true
	}
	w.pens.last = de.time
	t := &p.tool
	t.in = true
	t.pos = f32.Pt(float32(de.event_x), float32(de.event_y))
	t.moved = true
	var v C.double
	if C.gio_xi_valuator(de, C.int(p.pressure.n), &v) != 0 {
		t.read.pressure = p.pressure.norm(float64(v))
	}
	if C.gio_xi_valuator(de, C.int(p.tiltX.n), &v) != 0 {
		t.read.tilt.X = p.tiltX.degrees(float64(v))
	}
	if C.gio_xi_valuator(de, C.int(p.tiltY.n), &v) != 0 {
		t.read.tilt.Y = p.tiltY.degrees(float64(v))
	}
	switch de.evtype {
	case C.XI_ButtonPress, C.XI_ButtonRelease:
		down := de.evtype == C.XI_ButtonPress
		switch de.detail {
		case 1:
			if down {
				t.pressed = true
			} else {
				t.released = true
			}
		case 2, 3:
			t.barrel = down
		}
	}
	base := pointer.Event{
		PointerID: pointer.ID(penIDBase + int(de.deviceid)),
		Time:      time.Duration(de.time) * time.Millisecond,
		Modifiers: w.xkb.Modifiers(),
	}
	for _, e := range t.frame(base) {
		w.ProcessEvent(e)
	}
	return true
}

// fromPen reports whether a core pointer event at time t was made by a
// pen, whose own events were already sent.
func (w *x11Window) fromPen(t C.Time) bool {
	return w.pens.opcode != 0 && t == w.pens.last && len(w.pens.pens) > 0
}
