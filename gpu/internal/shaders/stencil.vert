#version 310 es

// SPDX-License-Identifier: Unlicense OR MIT

// The vertex program for gioui.org/shader/gio's stencil.frag, which
// draws the area under a curve into a coverage texture. It differs from
// the one there in the corners of the curve's quad.

#extension GL_GOOGLE_include_directive : enable

precision highp float;

#include "common.h"

layout(push_constant) uniform Block {
	vec4 transform;
	vec2 pathOffset;
} _block;

layout(location=0) in float corner;
layout(location=1) in float maxy;
layout(location=2) in vec2 from;
layout(location=3) in vec2 ctrl;
layout(location=4) in vec2 to;

layout(location=0) out vec2 vFrom;
layout(location=1) out vec2 vCtrl;
layout(location=2) out vec2 vTo;

void main() {
	vec2 from = from + _block.pathOffset;
	vec2 ctrl = ctrl + _block.pathOffset;
	vec2 to = to + _block.pathOffset;
	float maxy = maxy + _block.pathOffset.y;
	// The quad holds the pixels that the curve touches, and those below
	// them, as far as the path goes. Its corners are corners of pixels:
	// a GPU moves a vertex to the nearest point of a grid, of 1/256 or
	// only 1/16 of a pixel, and with it what it interpolates. Anywhere
	// else the curve would move too, each curve by another bit, and
	// leave a gap at the next one.
	vec2 pos;
	float c = corner;
	if (c >= 0.375) {
		// North.
		c -= 0.5;
		pos.y = ceil(maxy);
	} else {
		// South.
		pos.y = floor(min(min(from.y, ctrl.y), to.y));
	}
	if (c >= 0.125) {
		// East.
		pos.x = ceil(max(max(from.x, ctrl.x), to.x));
	} else {
		// West.
		pos.x = floor(min(min(from.x, ctrl.x), to.x));
	}
	vFrom = from-pos;
	vCtrl = ctrl-pos;
	vTo = to-pos;
	pos = pos*_block.transform.xy + _block.transform.zw;
	gl_Position = vec4(transform3x2(fboTransform, vec3(pos, 0)), 1);
}
