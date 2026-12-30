// SPDX-License-Identifier: Unlicense OR MIT

package app

import (
	"math"
	"testing"

	"github.com/Poseidoncode/loaves/f32"
	"github.com/Poseidoncode/loaves/io/pointer"
)

// A pen comes into range, touches with rising pressure, lifts, and
// leaves while touching (the tablet lost it): the frames give hover,
// press, drag, release and a release on leaving.
func TestPenToolFrames(t *testing.T) {
	var tool penTool
	base := pointer.Event{PointerID: 7}
	step := func(set func(), want ...pointer.Kind) []pointer.Event {
		t.Helper()
		set()
		evs := tool.frame(base)
		if len(evs) != len(want) {
			t.Fatalf("got %d events %v, want %v", len(evs), evs, want)
		}
		for i, e := range evs {
			if e.Kind != want[i] || e.Source != pointer.Pen || e.PointerID != 7 {
				t.Fatalf("event %d: %v", i, e)
			}
		}
		return evs
	}
	step(func() { tool.in, tool.pos, tool.moved = true, f32.Pt(10, 10), true }, pointer.Move)
	evs := step(func() { tool.pressed, tool.read.pressure = true, 0.2 }, pointer.Press)
	if evs[0].Pressure != 0.2 || evs[0].Buttons != pointer.ButtonPrimary {
		t.Fatalf("press %v", evs[0])
	}
	evs = step(func() { tool.pos, tool.moved, tool.read.pressure = f32.Pt(12, 10), true, 0.6 }, pointer.Move)
	if evs[0].Pressure != 0.6 || evs[0].Position != f32.Pt(12, 10) {
		t.Fatalf("drag %v", evs[0])
	}
	evs = step(func() { tool.released = true }, pointer.Release)
	if evs[0].Buttons != 0 || evs[0].Pressure != 0 {
		t.Fatalf("release %v", evs[0])
	}
	step(func() { tool.pressed = true }, pointer.Press)
	step(func() { tool.left = true }, pointer.Release)
	step(func() { tool.pos, tool.moved = f32.Pt(1, 1), true }) // out of range: nothing
	tool.eraser = true
	evs = step(func() { tool.in, tool.moved = true, true }, pointer.Move)
	if !evs[0].Eraser {
		t.Fatal("an eraser tool must report Eraser")
	}
}

func TestMacAndIOSReadings(t *testing.T) {
	r := macPenReading(pointer.ButtonPrimary|pointer.ButtonSecondary, 0.5, 1, 1, 30, true)
	if r.pressure != 0.5 || r.tilt != f32.Pt(60, -60) || r.twist != -30 || !r.contact || !r.barrel || !r.eraser {
		t.Fatalf("macOS reading %+v", r)
	}
	upright := iosPenReading(0.3, math.Pi/2, 0, true)
	if math.Abs(float64(upright.tilt.X)) > 0.01 || math.Abs(float64(upright.tilt.Y)) > 0.01 || upright.pressure != 0.3 {
		t.Fatalf("upright pencil %+v", upright)
	}
	// Leaning 45° toward +Y.
	lean := iosPenReading(-1, math.Pi/4, math.Pi/2, true)
	if math.Abs(float64(lean.tilt.Y)-45) > 0.01 || math.Abs(float64(lean.tilt.X)) > 0.01 {
		t.Fatalf("leaning pencil %+v", lean)
	}
	if e := penEvent(pointer.Event{}, lean); e.Pressure != 1 {
		t.Fatalf("unknown force must give pressure 1, got %v", e.Pressure)
	}
}
