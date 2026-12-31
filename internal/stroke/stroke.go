// SPDX-License-Identifier: Unlicense OR MIT

// Most of the algorithms to compute strokes and their offsets have been
// extracted, adapted from (and used as a reference implementation):
//  - github.com/tdewolff/canvas (Licensed under MIT)
//
// These algorithms have been implemented from:
//  Fast, precise flattening of cubic Bézier path and offset curves
//   Thomas F. Hain, et al.
//
// An electronic version is available at:
//  https://seant23.files.wordpress.com/2010/11/fastpreciseflatteningofbeziercurve.pdf
//
// Possible improvements (in term of speed and/or accuracy) on these
// algorithms are:
//
//  - Polar Stroking: New Theory and Methods for Stroking Paths,
//    M. Kilgard
//    https://arxiv.org/pdf/2007.00308.pdf
//
//  - https://raphlinus.github.io/graphics/curves/2019/12/23/flatten-quadbez.html
//    R. Levien

// Package stroke implements conversion of strokes to filled outlines. It is used as a
// fallback for stroke configurations not natively supported by the renderer.
package stroke

import (
	"encoding/binary"
	"math"

	"github.com/Poseidoncode/loaves/internal/f32"
	"github.com/Poseidoncode/loaves/internal/ops"
	"github.com/Poseidoncode/loaves/internal/scene"
)

// The following are copies of types from op/clip to avoid a circular import of
// that package.
// TODO: when the old renderer is gone, this package can be merged with
// op/clip, eliminating the duplicate types.
type StrokeStyle struct {
	Width float32
}

// strokeTolerance is used to reconcile rounding errors arising
// when splitting quads into smaller and smaller segments to approximate
// them into straight lines, and when joining back segments.
//
// The magic value of 0.01 was found by striking a compromise between
// aesthetic looking (curves did look like curves, even after linearization)
// and speed.
const strokeTolerance = 0.01

// lineFastPath offsets straight segments without flattening them as
// curves. Tests turn it off to compare with the general way.
var lineFastPath = true

type QuadSegment struct {
	From, Ctrl, To f32.Point
}

type StrokeQuad struct {
	Contour uint32
	Quad    QuadSegment
}

type strokeState struct {
	p0, p1 f32.Point // p0 is the start point, p1 the end point.
	n0, n1 f32.Point // n0 is the normal vector at the start point, n1 at the end point.
	ctl    f32.Point // ctl is the control point of the quadratic Bézier segment.
	// line is set for a straight segment, whose control point is the
	// midpoint of its ends, as decodeToStrokeQuads makes for lines.
	line bool
}

type StrokeQuads []StrokeQuad

func (qs *StrokeQuads) pen() f32.Point {
	return (*qs)[len(*qs)-1].Quad.To
}

func (qs *StrokeQuads) lineTo(pt f32.Point) {
	end := qs.pen()
	*qs = append(*qs, StrokeQuad{
		Quad: QuadSegment{
			From: end,
			Ctrl: end.Add(pt).Mul(0.5),
			To:   pt,
		},
	})
}

func (qs *StrokeQuads) arc(f1, f2 f32.Point, angle float32) {
	pen := qs.pen()
	f1, f2 = f1.Add(pen), f2.Add(pen)
	r := max(dist(f1, pen), dist(f2, pen))
	m, segments := arcTransform(pen, f1, f2, angle, arcSegments(r, angle))
	for range segments {
		p0 := qs.pen()
		p1 := m.Transform(p0)
		p2 := m.Transform(p1)
		ctl := p1.Mul(2).Sub(p0.Add(p2).Mul(.5))
		*qs = append(*qs, StrokeQuad{
			Quad: QuadSegment{
				From: p0, Ctrl: ctl, To: p2,
			},
		})
	}
}

// Stroker converts strokes to filled outlines. It keeps its buffers from
// one call to the next, so that stroking the paths of every frame doesn't
// allocate once the buffers have grown. The zero Stroker is ready to use.
type Stroker struct {
	quads   StrokeQuads // the path, decoded
	scratch []QuadSegment
	states  []strokeState
	seg     StrokeQuads // one flattened segment
	rhs     StrokeQuads
	lhs     StrokeQuads
	out     StrokeQuads
}

// Stroke returns the outline of the path in pathData stroked with style.
// The result is valid until the next call.
func (s *Stroker) Stroke(style StrokeStyle, pathData []byte) StrokeQuads {
	s.quads = decodeToStrokeQuads(s.quads[:0], &s.scratch, pathData)
	s.out = s.out[:0]
	hw := 0.5 * style.Width
	// Stroke each contour: each run of quads with the same contour
	// number, as split at move-to boundaries.
	for qs := s.quads; len(qs) > 0; {
		n := 1
		for n < len(qs) && qs[n].Contour == qs[0].Contour {
			n++
		}
		s.strokeContour(qs[:n], hw, style)
		qs = qs[n:]
	}
	return s.out
}

// strokeContour appends the outline of one contour to s.out.
func (s *Stroker) strokeContour(ps StrokeQuads, hw float32, style StrokeStyle) {
	if !s.offset(ps, hw, style) {
		s.out = s.out.append(s.rhs)
		return
	}
	// Closed path.
	// Inner path should go opposite direction to cancel outer path.
	if ps.ccw() {
		s.lhs.reverse()
		s.out = s.out.append(s.rhs)
		s.out = s.out.append(s.lhs)
	} else {
		s.rhs.reverse()
		s.out = s.out.append(s.lhs)
		s.out = s.out.append(s.rhs)
	}
}

// offset computes the right-hand and left-hand sides of the contour qs,
// offset by the half-width hw, into s.rhs and s.lhs, and reports whether
// the contour is closed. The stroke handles how segments are joined and
// ends are capped. For an open contour s.rhs holds the whole outline.
func (s *Stroker) offset(qs StrokeQuads, hw float32, stroke StrokeStyle) (closed bool) {
	var (
		beg = qs[0].Quad.From
		end = qs[len(qs)-1].Quad.To
	)
	closed = beg == end
	states := s.states[:0]
	for i := range qs {
		q := qs[i].Quad

		states = append(states, strokeState{
			p0:   q.From,
			p1:   q.To,
			n0:   strokePathNorm(q.From, q.Ctrl, q.To, 0, hw),
			n1:   strokePathNorm(q.From, q.Ctrl, q.To, 1, hw),
			ctl:  q.Ctrl,
			line: lineFastPath && q.Ctrl == q.From.Add(q.To).Mul(.5) && q.From != q.To,
		})
	}
	s.states = states

	rhs, lhs := s.rhs[:0], s.lhs[:0]
	for i, state := range states {
		if state.line {
			// The offset of a line is the line moved by its normal.
			rhs = rhs.appendLine(state.p0.Add(state.n0), state.p1.Add(state.n1))
			lhs = lhs.appendLine(state.p0.Sub(state.n0), state.p1.Sub(state.n1))
		} else {
			s.seg = flattenQuadBezier(s.seg[:0], state.p0, state.ctl, state.p1, +hw, strokeTolerance)
			rhs = rhs.append(s.seg)
			s.seg = flattenQuadBezier(s.seg[:0], state.p0, state.ctl, state.p1, -hw, strokeTolerance)
			lhs = lhs.append(s.seg)
		}

		// join the current and next segments
		if hasNext := i+1 < len(states); hasNext || closed {
			var next strokeState
			switch {
			case hasNext:
				next = states[i+1]
			case closed:
				next = states[0]
			}
			if state.n1 != next.n0 {
				strokePathRoundJoin(&rhs, &lhs, hw, state.p1, state.n1, next.n0)
			}
		}
	}

	if closed {
		rhs.close()
		lhs.close()
		s.rhs, s.lhs = rhs, lhs
		return true
	}

	qbeg := &states[0]
	qend := &states[len(states)-1]

	// Default to counter-clockwise direction.
	lhs.reverse()
	strokePathCap(stroke, &rhs, hw, qend.p1, qend.n1)

	rhs = rhs.append(lhs)
	strokePathCap(stroke, &rhs, hw, qbeg.p0, qbeg.n0.Mul(-1))

	rhs.close()

	s.rhs, s.lhs = rhs, lhs
	return false
}

func (qs *StrokeQuads) close() {
	p0 := (*qs)[len(*qs)-1].Quad.To
	p1 := (*qs)[0].Quad.From

	if p1 == p0 {
		return
	}

	*qs = append(*qs, StrokeQuad{
		Quad: QuadSegment{
			From: p0,
			Ctrl: p0.Add(p1).Mul(0.5),
			To:   p1,
		},
	})
}

// ccw returns whether the contour is counter-clockwise.
func (qs StrokeQuads) ccw() bool {
	// Use the Shoelace formula:
	//  https://en.wikipedia.org/wiki/Shoelace_formula
	var area float32
	for i := 1; i < len(qs); i++ {
		pi := qs[i].Quad.To
		pj := qs[i-1].Quad.To
		area += (pi.X - pj.X) * (pi.Y + pj.Y)
	}
	return area <= 0.0
}

// reverse reverses the direction of the quads in place.
func (qs StrokeQuads) reverse() {
	for i, j := 0, len(qs)-1; i <= j; i, j = i+1, j-1 {
		qi, qj := qs[i], qs[j]
		qi.Quad.To, qi.Quad.From = qi.Quad.From, qi.Quad.To
		qj.Quad.To, qj.Quad.From = qj.Quad.From, qj.Quad.To
		qs[i], qs[j] = qj, qi
	}
}

// append appends ps to qs, copying ps.
func (qs StrokeQuads) append(ps StrokeQuads) StrokeQuads {
	if len(ps) == 0 {
		return qs
	}

	// Consolidate quads and smooth out rounding errors.
	// We need to also check for the strokeTolerance to correctly handle
	// join/cap points or on-purpose disjoint quads.
	if len(qs) > 0 {
		p0 := qs[len(qs)-1].Quad.To
		p1 := ps[0].Quad.From
		if p0 != p1 && lenPt(p0.Sub(p1)) < strokeTolerance {
			qs = append(qs, StrokeQuad{
				Quad: QuadSegment{
					From: p0,
					Ctrl: p0.Add(p1).Mul(0.5),
					To:   p1,
				},
			})
		}
	}
	return append(qs, ps...)
}

// appendLine is like append of the one line from p0 to p1, without
// making a slice of it.
func (qs StrokeQuads) appendLine(p0, p1 f32.Point) StrokeQuads {
	if len(qs) > 0 {
		if end := qs[len(qs)-1].Quad.To; end != p0 && lenPt(end.Sub(p0)) < strokeTolerance {
			qs = append(qs, StrokeQuad{Quad: QuadSegment{From: end, Ctrl: end.Add(p0).Mul(0.5), To: p0}})
		}
	}
	return append(qs, StrokeQuad{Quad: QuadSegment{From: p0, Ctrl: p0.Add(p1).Mul(0.5), To: p1}})
}

func (q QuadSegment) Transform(t f32.Affine2D) QuadSegment {
	q.From = t.Transform(q.From)
	q.Ctrl = t.Transform(q.Ctrl)
	q.To = t.Transform(q.To)
	return q
}

// strokePathNorm returns the normal vector at t.
func strokePathNorm(p0, p1, p2 f32.Point, t, d float32) f32.Point {
	switch t {
	case 0:
		n := p1.Sub(p0)
		if n.X == 0 && n.Y == 0 {
			return f32.Point{}
		}
		n = rot90CW(n)
		return normPt(n, d)
	case 1:
		n := p2.Sub(p1)
		if n.X == 0 && n.Y == 0 {
			return f32.Point{}
		}
		n = rot90CW(n)
		return normPt(n, d)
	}
	panic("impossible")
}

func rot90CW(p f32.Point) f32.Point { return f32.Pt(+p.Y, -p.X) }

func normPt(p f32.Point, l float32) f32.Point {
	if (p.X == 0 && p.Y == 0) || l == 0 {
		return f32.Point{}
	}
	isVerticalUnit := p.X == 0 && (p.Y == l || p.Y == -l)
	isHorizontalUnit := p.Y == 0 && (p.X == l || p.X == -l)
	if isVerticalUnit || isHorizontalUnit {
		if math.Signbit(float64(l)) {
			return f32.Point{X: -p.X, Y: -p.Y}
		} else {
			return f32.Point{X: p.X, Y: p.Y}
		}
	}
	d := math.Hypot(float64(p.X), float64(p.Y))
	l64 := float64(l)
	if math.Abs(d-l64) < 1e-10 {
		if math.Signbit(float64(l)) {
			return f32.Point{X: -p.X, Y: -p.Y}
		} else {
			return f32.Point{X: p.X, Y: p.Y}
		}
	}
	n := float32(l64 / d)
	return f32.Point{X: p.X * n, Y: p.Y * n}
}

func lenPt(p f32.Point) float32 {
	return float32(math.Hypot(float64(p.X), float64(p.Y)))
}

func perpDot(p, q f32.Point) float32 {
	return p.X*q.Y - p.Y*q.X
}

func angleBetween(n0, n1 f32.Point) float64 {
	angle := math.Atan2(float64(n1.Y), float64(n1.X)) -
		math.Atan2(float64(n0.Y), float64(n0.X))
	// Keep joins on the shortest arc when atan2 wraps at +/-Pi.
	return math.Remainder(angle, 2*math.Pi)
}

// quadBezierSample returns the point on the Bézier curve at t.
//
//	B(t) = (1-t)^2 P0 + 2(1-t)t P1 + t^2 P2
func quadBezierSample(p0, p1, p2 f32.Point, t float32) f32.Point {
	t1 := 1 - t
	c0 := t1 * t1
	c1 := 2 * t1 * t
	c2 := t * t

	o := p0.Mul(c0)
	o = o.Add(p1.Mul(c1))
	o = o.Add(p2.Mul(c2))
	return o
}

// flattenQuadBezier splits a Bézier quadratic curve into linear sub-segments,
// themselves also encoded as Bézier (degenerate, flat) quadratic curves.
func flattenQuadBezier(qs StrokeQuads, p0, p1, p2 f32.Point, d, flatness float32) StrokeQuads {
	var (
		t      float32
		flat64 = float64(flatness)
	)
	for t < 1 {
		s2 := float64((p2.X-p0.X)*(p1.Y-p0.Y) - (p2.Y-p0.Y)*(p1.X-p0.X))
		den := math.Hypot(float64(p1.X-p0.X), float64(p1.Y-p0.Y))
		if s2*den == 0.0 {
			break
		}

		s2 /= den
		t = 2.0 * float32(math.Sqrt(flat64/3.0/math.Abs(s2)))
		if t >= 1.0 {
			break
		}
		var q0, q1, q2 f32.Point
		q0, q1, q2, p0, p1, p2 = quadBezierSplit(p0, p1, p2, t)
		qs.addLine(q0, q1, q2, 0, d)
	}
	qs.addLine(p0, p1, p2, 1, d)
	return qs
}

func (qs *StrokeQuads) addLine(p0, ctrl, p1 f32.Point, t, d float32) {
	switch i := len(*qs); i {
	case 0:
		p0 = p0.Add(strokePathNorm(p0, ctrl, p1, 0, d))
	default:
		// Address possible rounding errors and use previous point.
		p0 = (*qs)[i-1].Quad.To
	}

	p1 = p1.Add(strokePathNorm(p0, ctrl, p1, 1, d))

	*qs = append(*qs,
		StrokeQuad{
			Quad: QuadSegment{
				From: p0,
				Ctrl: p0.Add(p1).Mul(0.5),
				To:   p1,
			},
		},
	)
}

// quadInterp returns the interpolated point at t.
func quadInterp(p, q f32.Point, t float32) f32.Point {
	return f32.Pt(
		(1-t)*p.X+t*q.X,
		(1-t)*p.Y+t*q.Y,
	)
}

// quadBezierSplit returns the pair of triplets (from,ctrl,to) Bézier curve,
// split before (resp. after) the provided parametric t value.
func quadBezierSplit(p0, p1, p2 f32.Point, t float32) (f32.Point, f32.Point, f32.Point, f32.Point, f32.Point, f32.Point) {
	var (
		b0 = p0
		b1 = quadInterp(p0, p1, t)
		b2 = quadBezierSample(p0, p1, p2, t)

		a0 = b2
		a1 = quadInterp(p1, p2, t)
		a2 = p2
	)

	return b0, b1, b2, a0, a1, a2
}

// strokePathRoundJoin joins the two paths rhs and lhs, creating an arc.
func strokePathRoundJoin(rhs, lhs *StrokeQuads, hw float32, pivot, n0, n1 f32.Point) {
	rp := pivot.Add(n1)
	lp := pivot.Sub(n1)
	if !joinNeedsArc(hw, n0, n1) {
		// The arc would be closer to a straight line than the
		// tolerance, as for most joins of a dense polyline such as a
		// chart's.
		rhs.lineTo(rp)
		lhs.lineTo(lp)
		return
	}
	angle := angleBetween(n0, n1)
	switch {
	case angle <= 0:
		// Path bends to the right, ie. CW (or 180 degree turn).
		c := pivot.Sub(lhs.pen())
		lhs.arc(c, c, float32(angle))
		lhs.lineTo(lp) // Add a line to accommodate for rounding errors.
		rhs.lineTo(rp)
	default:
		// Path bends to the left, ie. CCW.
		c := pivot.Sub(rhs.pen())
		rhs.arc(c, c, float32(angle))
		rhs.lineTo(rp) // Add a line to accommodate for rounding errors.
		lhs.lineTo(lp)
	}
}

// joinNeedsArc reports whether the round join of two segments with the
// normals n0 and n1, both of length hw, strays further than
// strokeTolerance from a straight line: whether its sagitta,
// hw·(1-cos(θ/2)), is at least strokeTolerance, θ being the angle
// between the normals.
func joinNeedsArc(hw float32, n0, n1 f32.Point) bool {
	hh := float64(hw) * float64(hw)
	if hh == 0 {
		return false
	}
	cos := (float64(n0.X)*float64(n1.X) + float64(n0.Y)*float64(n1.Y)) / hh
	cos = max(-1, min(1, cos))
	return float64(hw)*(1-math.Sqrt((1+cos)/2)) >= strokeTolerance
}

// strokePathCap caps the provided path qs, according to the provided stroke operation.
func strokePathCap(stroke StrokeStyle, qs *StrokeQuads, hw float32, pivot, n0 f32.Point) {
	strokePathRoundCap(qs, hw, pivot, n0)
}

// strokePathRoundCap caps the start or end of a path with a round cap.
func strokePathRoundCap(qs *StrokeQuads, hw float32, pivot, n0 f32.Point) {
	c := pivot.Sub(qs.pen())
	qs.arc(c, c, math.Pi)
}

// ArcTransform computes a transformation that can be used for generating quadratic bézier
// curve approximations for an arc.
//
// The math is extracted from the following paper:
//
//	"Drawing an elliptical arc using polylines, quadratic or
//	 cubic Bezier curves", L. Maisonobe
//
// An electronic version may be found at:
//
//	http://spaceroots.org/documents/ellipse/elliptical-arc.pdf
func ArcTransform(p, f1, f2 f32.Point, angle float32) (transform f32.Affine2D, segments int) {
	const segmentsPerCircle = 16
	const anglePerSegment = 2 * math.Pi / segmentsPerCircle
	return arcTransform(p, f1, f2, angle, segmentsFor(angle, anglePerSegment))
}

// arcSegments returns how many quadratic Béziers approximate an arc of
// the radius r and angle: no more than ArcTransform's 16 per circle, and
// with none longer than a pixel along the circle or a quarter circle.
// The error of one spanning φ radians is about 0.002·r·φ⁴, within
// strokeTolerance at those lengths. Longer spans would be within it
// too for wider arcs, but change the coverage of their antialiased
// edges, so only thin strokes, such as a chart's 2 pixel line, draw
// fewer: its round caps take 4 segments instead of 8.
func arcSegments(r float64, angle float32) int {
	span := math.Pi / 2
	if r > 0 {
		span = min(span, 1/r)
	}
	return segmentsFor(angle, max(span, 2*math.Pi/16))
}

// segmentsFor returns how many spans of at most span radians make up
// angle, at least one. It divides in float32 so that a half circle at
// 16 per circle is 8 segments, not 9.
func segmentsFor(angle float32, span float64) int {
	s := angle / float32(span)
	if s < 0 {
		s = -s
	}
	return max(1, int(math.Ceil(float64(s))))
}

// arcTransform is ArcTransform with the number of segments given.
func arcTransform(p, f1, f2 f32.Point, angle float32, segments int) (transform f32.Affine2D, _ int) {
	var rx, ry, alpha float64
	if f1 == f2 {
		// degenerate case of a circle.
		rx = dist(f1, p)
		ry = rx
	} else {
		// semi-major axis: 2a = |PF1| + |PF2|
		a := 0.5 * (dist(f1, p) + dist(f2, p))
		// semi-minor axis: c^2 = a^2 - b^2 (c: focal distance)
		c := dist(f1, f2) * 0.5
		b := math.Sqrt(a*a - c*c)
		switch {
		case a > b:
			rx = a
			ry = b
		default:
			rx = b
			ry = a
		}
		if f1.X == f2.X {
			// special case of a "vertical" ellipse.
			alpha = math.Pi / 2
			if f1.Y < f2.Y {
				alpha = -alpha
			}
		} else {
			x := float64(f1.X-f2.X) * 0.5
			if x < 0 {
				x = -x
			}
			alpha = math.Acos(x / c)
		}
	}

	θ := angle / float32(segments)
	ref := f32.AffineId() // transform from absolute frame to ellipse-based one
	rot := f32.AffineId() // rotation matrix for each segment
	inv := f32.AffineId() // transform from ellipse-based frame to absolute one
	center := f32.Point{
		X: 0.5 * (f1.X + f2.X),
		Y: 0.5 * (f1.Y + f2.Y),
	}
	ref = ref.Offset(f32.Point{}.Sub(center))
	ref = ref.Rotate(f32.Point{}, float32(-alpha))
	ref = ref.Scale(f32.Point{}, f32.Point{
		X: float32(1 / rx),
		Y: float32(1 / ry),
	})
	inv = ref.Invert()
	rot = rot.Rotate(f32.Point{}, 0.5*θ)

	// Instead of invoking math.Sincos for every segment, compute a rotation
	// matrix once and apply for each segment.
	// Before applying the rotation matrix rot, transform the coordinates
	// to a frame centered to the ellipse (and warped into a unit circle), then rotate.
	// Finally, transform back into the original frame.
	return inv.Mul(rot).Mul(ref), segments
}

func dist(p1, p2 f32.Point) float64 {
	var (
		x1 = float64(p1.X)
		y1 = float64(p1.Y)
		x2 = float64(p2.X)
		y2 = float64(p2.Y)
		dx = x2 - x1
		dy = y2 - y1
	)
	return math.Hypot(dx, dy)
}

// StrokePathCommands returns the outline of the path in scene stroked
// with style. To stroke many paths, use a Stroker, which reuses its
// buffers.
func StrokePathCommands(style StrokeStyle, scene []byte) StrokeQuads {
	var s Stroker
	return s.Stroke(style, scene)
}

// decodeToStrokeQuads appends the quads of the scene commands in
// pathData to quads, ready to stroke. scratch is space for splitting
// cubic curves.
func decodeToStrokeQuads(quads StrokeQuads, scratch *[]QuadSegment, pathData []byte) StrokeQuads {
	for len(pathData) >= scene.CommandSize+4 {
		contour := binary.LittleEndian.Uint32(pathData)
		cmd := ops.DecodeCommand(pathData[4:])
		switch cmd.Op() {
		case scene.OpLine:
			var q QuadSegment
			q.From, q.To = scene.DecodeLine(cmd)
			q.Ctrl = q.From.Add(q.To).Mul(.5)
			quads = append(quads, StrokeQuad{Contour: contour, Quad: q})
		case scene.OpGap:
			// Ignore gaps for strokes.
		case scene.OpQuad:
			var q QuadSegment
			q.From, q.Ctrl, q.To = scene.DecodeQuad(cmd)
			quads = append(quads, StrokeQuad{Contour: contour, Quad: q})
		case scene.OpCubic:
			from, ctrl0, ctrl1, to := scene.DecodeCubic(cmd)
			*scratch = SplitCubic(from, ctrl0, ctrl1, to, (*scratch)[:0])
			for _, q := range *scratch {
				quads = append(quads, StrokeQuad{Contour: contour, Quad: q})
			}
		default:
			panic("unsupported scene command")
		}
		pathData = pathData[scene.CommandSize+4:]
	}
	return quads
}

func SplitCubic(from, ctrl0, ctrl1, to f32.Point, quads []QuadSegment) []QuadSegment {
	// Set the maximum distance proportionally to the longest side
	// of the bounding rectangle.
	hull := f32.Rectangle{
		Min: from,
		Max: ctrl0,
	}.Canon().Union(f32.Rectangle{
		Min: ctrl1,
		Max: to,
	}.Canon())
	l := hull.Dx()
	if h := hull.Dy(); h > l {
		l = h
	}
	maxDist := l * 0.001
	approxCubeTo(&quads, 0, maxDist*maxDist, from, ctrl0, ctrl1, to)
	return quads
}

// approxCubeTo approximates a cubic Bézier by a series of quadratic
// curves.
func approxCubeTo(quads *[]QuadSegment, splits int, maxDistSq float32, from, ctrl0, ctrl1, to f32.Point) int {
	// The idea is from
	// https://caffeineowl.com/graphics/2d/vectorial/cubic2quad01.html
	// where a quadratic approximates a cubic by eliminating its t³ term
	// from its polynomial expression anchored at the starting point:
	//
	// P(t) = pen + 3t(ctrl0 - pen) + 3t²(ctrl1 - 2ctrl0 + pen) + t³(to - 3ctrl1 + 3ctrl0 - pen)
	//
	// The control point for the new quadratic Q1 that shares starting point, pen, with P is
	//
	// C1 = (3ctrl0 - pen)/2
	//
	// The reverse cubic anchored at the end point has the polynomial
	//
	// P'(t) = to + 3t(ctrl1 - to) + 3t²(ctrl0 - 2ctrl1 + to) + t³(pen - 3ctrl0 + 3ctrl1 - to)
	//
	// The corresponding quadratic Q2 that shares the end point, to, with P has control
	// point
	//
	// C2 = (3ctrl1 - to)/2
	//
	// The combined quadratic Bézier, Q, shares both start and end points with its cubic
	// and use the midpoint between the two curves Q1 and Q2 as control point:
	//
	// C = (3ctrl0 - pen + 3ctrl1 - to)/4
	// using, q0 := 3ctrl0 - pen, q1 := 3ctrl1 - to
	// C = (q0 + q1)/4
	q0 := ctrl0.Mul(3).Sub(from)
	q1 := ctrl1.Mul(3).Sub(to)
	c := q0.Add(q1).Mul(1.0 / 4.0)
	const maxSplits = 32
	if splits >= maxSplits {
		*quads = append(*quads, QuadSegment{From: from, Ctrl: c, To: to})
		return splits
	}
	// The maximum distance between the cubic P and its approximation Q given t
	// can be shown to be
	//
	// d = sqrt(3)/36 * |to - 3ctrl1 + 3ctrl0 - pen|
	// reusing, q0 := 3ctrl0 - pen, q1 := 3ctrl1 - to
	// d = sqrt(3)/36 * |-q1 + q0|
	//
	// To save a square root, compare d² with the squared tolerance.
	v := q0.Sub(q1)
	d2 := (v.X*v.X + v.Y*v.Y) * 3 / (36 * 36)
	if d2 <= maxDistSq {
		*quads = append(*quads, QuadSegment{From: from, Ctrl: c, To: to})
		return splits
	}
	// De Casteljau split the curve and approximate the halves.
	t := float32(0.5)
	c0 := from.Add(ctrl0.Sub(from).Mul(t))
	c1 := ctrl0.Add(ctrl1.Sub(ctrl0).Mul(t))
	c2 := ctrl1.Add(to.Sub(ctrl1).Mul(t))
	c01 := c0.Add(c1.Sub(c0).Mul(t))
	c12 := c1.Add(c2.Sub(c1).Mul(t))
	c0112 := c01.Add(c12.Sub(c01).Mul(t))
	splits++
	splits = approxCubeTo(quads, splits, maxDistSq, from, c0, c01, c0112)
	splits = approxCubeTo(quads, splits, maxDistSq, c0112, c12, c2, to)
	return splits
}
