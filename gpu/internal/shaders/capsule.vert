#version 310 es

// SPDX-License-Identifier: Unlicense OR MIT

#extension GL_GOOGLE_include_directive : enable

precision highp float;

#include "common.h"

// capsule.vert draws the coverage of a line segment with round ends:
// the stroke of one segment of a polyline. A quad around the segment,
// widened by a pixel for antialiasing, covers it.

layout(push_constant) uniform Block {
	vec4 transform;
	vec2 pathOffset;
} _block;

// corner is 1 plus the corner of the quad: 0 for the start of the
// segment on its right side, 1 for its end, plus 2 for the left side.
layout(location=0) in float corner;
// halfWidth is half the width of the stroke.
layout(location=1) in float halfWidth;
layout(location=2) in vec2 from;
layout(location=3) in vec2 to;
// clip holds, for the start and the end of the segment, the angle of
// the normal of the line that splits a join between two segments, so
// that every pixel of a join belongs to one of them. An angle past 4
// means no neighbour, and a round cap.
layout(location=4) in vec2 clip;

// vPos is the position relative to from.
layout(location=0) out vec2 vPos;
// vSeg is the segment, to - from.
layout(location=1) out vec2 vSeg;
layout(location=2) out float vHalfWidth;
// vStartN and vEndN are the normals of the split lines through from
// and to, pointing along the segment; zero where there is none.
layout(location=3) out vec2 vStartN;
layout(location=4) out vec2 vEndN;

void main() {
	vec2 from = from + _block.pathOffset;
	vec2 to = to + _block.pathOffset;
	vec2 seg = to - from;
	float len = length(seg);
	vec2 dir = len > 0.0 ? seg/len : vec2(1.0, 0.0);
	vec2 norm = vec2(-dir.y, dir.x);
	float c = corner - 1.0;
	float along = c >= 1.5 ? c - 2.0 : c;
	float side = c >= 1.5 ? 1.0 : -1.0;
	float ext = halfWidth + 1.0;
	vec2 pos = along >= 0.5 ? to + dir*ext : from - dir*ext;
	pos += norm*(side*ext);
	vPos = pos - from;
	vSeg = seg;
	vHalfWidth = halfWidth;
	vStartN = clip.x > 4.0 ? vec2(0.0) : vec2(cos(clip.x), sin(clip.x));
	vEndN = clip.y > 4.0 ? vec2(0.0) : vec2(cos(clip.y), sin(clip.y));
	pos = pos*_block.transform.xy + _block.transform.zw;
	gl_Position = vec4(transform3x2(fboTransform, vec3(pos, 0)), 1);
}
