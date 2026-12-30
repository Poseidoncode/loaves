// SPDX-License-Identifier: Unlicense OR MIT

package app

import (
	"testing"

	"github.com/Poseidoncode/loaves/f32"
	"github.com/Poseidoncode/loaves/io/pointer"
)

func TestPenEvent(t *testing.T) {
	e := penEvent(pointer.Event{Kind: pointer.Move, Buttons: pointer.ButtonPrimary}, penReading{pressure: 0.4, contact: false, tilt: f32.Pt(20, -100), twist: -30})
	if e.Source != pointer.Pen || e.Buttons != 0 || e.Pressure != 0 || e.Tilt != f32.Pt(20, -90) || e.Twist != 330 {
		t.Errorf("hovering pen: %+v", e)
	}
	e = penEvent(pointer.Event{Kind: pointer.Press}, penReading{pressure: 0.4, contact: true, barrel: true, eraser: true})
	if e.Buttons != pointer.ButtonPrimary|pointer.ButtonSecondary || e.Pressure != 0.4 || !e.Eraser {
		t.Errorf("touching pen: %+v", e)
	}
	e = penEvent(pointer.Event{Kind: pointer.Drag}, penReading{pressure: -1, contact: true})
	if e.Pressure != 1 {
		t.Errorf("pen without pressure: %v, want 1 while touching", e.Pressure)
	}
}

func TestHimetricToPixels(t *testing.T) {
	// A 2540-unit (one inch at 0.01 mm) area over 96 screen pixels at
	// (100, 200).
	p, ok := himetricToPixels(1270, 635, [4]int32{0, 0, 2540, 2540}, [4]int32{100, 200, 196, 296})
	if !ok || p != f32.Pt(148, 224) {
		t.Errorf("got %v, %v", p, ok)
	}
	if _, ok := himetricToPixels(1, 1, [4]int32{5, 5, 5, 9}, [4]int32{0, 0, 10, 10}); ok {
		t.Error("an empty device area mapped")
	}
}
