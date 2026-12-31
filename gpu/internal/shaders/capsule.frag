#version 310 es

// SPDX-License-Identifier: Unlicense OR MIT

precision highp float;

layout(location=0) in highp vec2 vPos;
layout(location=1) in highp vec2 vSeg;
layout(location=2) in highp float vHalfWidth;
layout(location=3) in highp vec2 vStartN;
layout(location=4) in highp vec2 vEndN;

layout(location = 0) out vec4 fragCover;

void main() {
	// The distance from the middle of the fragment to the segment.
	float l2 = dot(vSeg, vSeg);
	float t = l2 > 0.0 ? clamp(dot(vPos, vSeg)/l2, 0.0, 1.0) : 0.0;
	float d = length(vPos - vSeg*t);
	// The part of the fragment's width inside the stroke, measured
	// across the stroke: exact for straight edges, and right for
	// strokes thinner than a pixel.
	float in0 = max(d - 0.5, -vHalfWidth);
	float in1 = min(d + 0.5, vHalfWidth);
	float c = clamp(in1 - in0, 0.0, 1.0);
	// Leave the other side of a join to the neighbouring segment.
	if (dot(vPos, vStartN) < 0.0 || dot(vPos - vSeg, vEndN) > 0.0) {
		c = 0.0;
	}
	fragCover.r = c;
}
