// SPDX-License-Identifier: Unlicense OR MIT

package app

import (
	"math"

	"github.com/Poseidoncode/loaves/f32"
	"github.com/Poseidoncode/loaves/io/pointer"
)

// penReading is one reading of a pen, in the platform-neutral form that
// the backends fill and penEvent turns into an event.
type penReading struct {
	// pressure is from 0 to 1, or negative when the pen doesn't sense it.
	pressure float32
	// tilt in degrees toward +X and +Y, twist in degrees clockwise;
	// zero where not reported.
	tilt  f32.Point
	twist float32
	// contact reports the tip touching; barrel the side button held;
	// eraser the eraser end or button in use.
	contact, barrel, eraser bool
}

// penEvent fills the pen fields of e from r: Source, Buttons, Pressure,
// Tilt, Twist and Eraser.
func penEvent(e pointer.Event, r penReading) pointer.Event {
	e.Source = pointer.Pen
	e.Buttons = 0
	if r.contact {
		e.Buttons |= pointer.ButtonPrimary
	}
	if r.barrel {
		e.Buttons |= pointer.ButtonSecondary
	}
	switch {
	case !r.contact:
		e.Pressure = 0
	case r.pressure < 0:
		e.Pressure = 1
	default:
		e.Pressure = max(0, min(1, r.pressure))
	}
	e.Tilt = f32.Pt(max(-90, min(90, r.tilt.X)), max(-90, min(90, r.tilt.Y)))
	e.Twist = r.twist
	for e.Twist < 0 {
		e.Twist += 360
	}
	for e.Twist >= 360 {
		e.Twist -= 360
	}
	e.Eraser = r.eraser
	return e
}

// himetricToPixels maps a point in a pointer device's himetric units to
// screen pixels, with fractions, given the device's area (dev) and the
// part of the screen it covers (disp), each as left, top, right, bottom.
// ok is false for an empty area.
func himetricToPixels(x, y int32, dev, disp [4]int32) (f32.Point, bool) {
	dw, dh := float32(dev[2]-dev[0]), float32(dev[3]-dev[1])
	if dw <= 0 || dh <= 0 {
		return f32.Point{}, false
	}
	sx := float32(disp[2]-disp[0]) / dw
	sy := float32(disp[3]-disp[1]) / dh
	return f32.Pt(float32(disp[0])+float32(x-dev[0])*sx, float32(disp[1])+float32(y-dev[1])*sy), true
}

// penIDBase numbers pens apart from the mouse and touches, on platforms
// whose pens have no pointer IDs of their own.
const penIDBase = 1 << 20

// penTool follows a pen that reports its changes piece by piece and then
// ends a frame, as Wayland's tablet tools and X11's input extension do.
// The backend sets the pending fields as changes arrive and calls frame.
type penTool struct {
	// eraser marks a tool that is an eraser, or a pen turned over.
	eraser bool

	in     bool // in range of the tablet, over a window of ours
	down   bool // the tip touches
	barrel bool // the side button is held
	pos    f32.Point
	read   penReading

	// Changes since the last frame.
	moved, pressed, released, left bool
}

// frame returns the events for the changes since the last frame, made
// from base (window, time, modifiers and pointer ID filled in).
func (t *penTool) frame(base pointer.Event) []pointer.Event {
	defer func() { t.moved, t.pressed, t.released, t.left = false, false, false, false }()
	var evs []pointer.Event
	ev := func(k pointer.Kind) {
		r := t.read
		r.contact = t.down
		r.barrel = t.barrel
		r.eraser = t.eraser || r.eraser
		e := base
		e.Kind = k
		e.Position = t.pos
		evs = append(evs, penEvent(e, r))
	}
	if t.moved && t.in {
		ev(pointer.Move)
	}
	if t.pressed && !t.down {
		t.down = true
		ev(pointer.Press)
	}
	if (t.released || t.left) && t.down {
		t.down = false
		ev(pointer.Release)
	}
	if t.left {
		t.in = false
		t.read = penReading{}
	}
	return evs
}

// macPenReading turns the readings of a macOS tablet event into a
// penReading. AppKit gives pressure from 0 to 1, tilt from -1 to 1 on
// each axis (taken as ±60°, the usual limit of tablets, with y turned to
// point down the screen) and rotation in degrees counterclockwise. The
// tip is the primary button and the barrel button the secondary.
func macPenReading(btns pointer.Buttons, pressure, tiltX, tiltY, rotation float32, eraser bool) penReading {
	return penReading{
		pressure: pressure,
		tilt:     f32.Pt(tiltX*60, -tiltY*60),
		twist:    -rotation,
		contact:  btns&pointer.ButtonPrimary != 0,
		barrel:   btns&pointer.ButtonSecondary != 0,
		eraser:   eraser,
	}
}

// iosPenReading turns an Apple Pencil touch into a penReading: force from
// 0 to 1 (negative when unknown), altitude from the screen in radians
// (π/2 upright) and azimuth in radians from the view's +X axis toward +Y.
// The tilt away from upright is split along X and Y by the azimuth.
func iosPenReading(force, altitude, azimuth float32, contact bool) penReading {
	tilt := 90 - float64(altitude)*180/math.Pi
	return penReading{
		pressure: force,
		tilt:     f32.Pt(float32(tilt*math.Cos(float64(azimuth))), float32(tilt*math.Sin(float64(azimuth)))),
		contact:  contact,
	}
}
