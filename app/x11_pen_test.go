// SPDX-License-Identifier: Unlicense OR MIT

//go:build ((linux && !android) || freebsd || openbsd) && !nox11

package app

import "testing"

func TestValuatorScales(t *testing.T) {
	p := valuator{n: 2, min: 0, max: 2047}
	if got := p.norm(2047); got != 1 {
		t.Errorf("full pressure %v", got)
	}
	if got := p.norm(0); got != 0 {
		t.Errorf("no pressure %v", got)
	}
	// libinput reports tilt in degrees.
	if got := (valuator{min: -90, max: 90}).degrees(30); got != 30 {
		t.Errorf("libinput tilt %v", got)
	}
	// The Wacom driver reports about ±64 for ±60°.
	if got := (valuator{min: -64, max: 63}).degrees(32); got != 32 {
		t.Errorf("small range taken as degrees: %v", got)
	}
	if got := (valuator{min: -9000, max: 9000}).degrees(9000); got != 60 {
		t.Errorf("wide range %v", got)
	}
}
