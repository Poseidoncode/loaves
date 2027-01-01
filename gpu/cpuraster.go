// SPDX-License-Identifier: Unlicense OR MIT

package gpu

import (
	"encoding/binary"
	"image"
	"math"
	"sync"

	"github.com/Poseidoncode/loaves/internal/f32"
)

// coverMask computes the coverage of a path in the pixels of a
// rectangle with the arithmetic of the stencil shaders, so the CPU draws
// the edges of shapes as the GPU does: each curve adds, to every pixel of
// the columns it spans, the signed area of the pixel below it, measured
// along the tangent at the middle of the column; a pixel's coverage is
// the absolute value of the sum, at most 1.
type coverMask struct {
	r image.Rectangle
	// acc holds, for each column, the area added to the pixels from a
	// row on down, row by row with one extra row.
	acc []float32
	// cov holds the coverage of each pixel, row by row, where spans
	// doesn't tell it.
	cov []float32
	// spans tells, for each row, where it is covered.
	spans []span
}

// span tells where a row of a mask is covered: nowhere outside lo to
// hi nor from zlo to zhi, and wholly from flo to fhi. Only the coverage
// of the other pixels is in the mask's values; the others aren't read,
// which saves most of the work for shapes such as rounded rectangles,
// covered whole but at their edges, and outlines, covered nowhere but
// near them.
type span struct {
	lo, hi, flo, fhi, zlo, zhi int32
}

// partial returns the ranges of the span whose coverage is in the
// mask's values, in order; some may be empty.
func (s span) partial() [3][2]int32 {
	// The full and empty runs, in order.
	a, b := [2]int32{s.flo, s.fhi}, [2]int32{s.zlo, s.zhi}
	if a[0] == a[1] {
		a = [2]int32{s.lo, s.lo}
	}
	if b[0] == b[1] {
		b = [2]int32{s.lo, s.lo}
	}
	if b[0] < a[0] {
		a, b = b, a
	}
	return [3][2]int32{{s.lo, a[0]}, {a[1], max(a[1], b[0])}, {max(a[1], b[1]), s.hi}}
}

// rowSpan finds the span of a row of coverage values.
func rowSpan(row []float32) span {
	lo := 0
	for lo < len(row) && row[lo] <= 0 {
		lo++
	}
	hi := len(row)
	for hi > lo && row[hi-1] <= 0 {
		hi--
	}
	bf, bl := lo, 0
	for i := lo; i < hi; {
		if row[i] < 1 {
			i++
			continue
		}
		j := i + 1
		for j < hi && row[j] >= 1 {
			j++
		}
		if j-i > bl {
			bf, bl = i, j-i
		}
		i = j
	}
	zf, zl := lo, 0
	for i := lo; i < hi; {
		if row[i] > 0 {
			i++
			continue
		}
		j := i + 1
		for j < hi && row[j] <= 0 {
			j++
		}
		if j-i > zl {
			zf, zl = i, j-i
		}
		i = j
	}
	return span{int32(lo), int32(hi), int32(bf), int32(bf + bl), int32(zf), int32(zf + zl)}
}

// rowSpanBytes is rowSpan for coverage in 255ths.
func rowSpanBytes(row []uint8) span {
	lo := 0
	for lo < len(row) && row[lo] == 0 {
		lo++
	}
	hi := len(row)
	for hi > lo && row[hi-1] == 0 {
		hi--
	}
	bf, bl := lo, 0
	for i := lo; i < hi; {
		if row[i] != 255 {
			i++
			continue
		}
		j := i + 1
		for j < hi && row[j] == 255 {
			j++
		}
		if j-i > bl {
			bf, bl = i, j-i
		}
		i = j
	}
	zf, zl := lo, 0
	for i := lo; i < hi; {
		if row[i] != 0 {
			i++
			continue
		}
		j := i + 1
		for j < hi && row[j] == 0 {
			j++
		}
		if j-i > zl {
			zf, zl = i, j-i
		}
		i = j
	}
	return span{int32(lo), int32(hi), int32(bf), int32(bf + bl), int32(zf), int32(zf + zl)}
}

// resize makes room for the coverage of r, without clearing it.
func (m *coverMask) resize(r image.Rectangle) {
	m.r = r
	w, h := r.Dx(), r.Dy()
	if cap(m.cov) < w*h {
		m.cov = make([]float32, w*h)
	}
	m.cov = m.cov[:w*h]
	if cap(m.spans) < h {
		m.spans = make([]span, h)
	}
	m.spans = m.spans[:h]
}

// at returns the coverage of pixel x of row y, which must lie in the
// row's span.
func (m *coverMask) at(y int, x int32) float32 {
	s := m.spans[y]
	if x >= s.flo && x < s.fhi {
		return 1
	}
	if x >= s.zlo && x < s.zhi {
		return 0
	}
	return m.cov[y*m.r.Dx()+int(x)]
}

// mul scales the coverage of m by that of o, over the same area.
func (m *coverMask) mul(o *coverMask) {
	w := m.r.Dx()
	for y := range m.spans {
		a, b := m.spans[y], o.spans[y]
		s := span{lo: max(a.lo, b.lo), hi: min(a.hi, b.hi)}
		if s.lo >= s.hi {
			m.spans[y] = span{}
			continue
		}
		s.flo, s.fhi = max(a.flo, b.flo, s.lo), min(a.fhi, b.fhi, s.hi)
		if s.flo >= s.fhi {
			s.flo, s.fhi = s.lo, s.lo
		}
		// Either empty run is empty in the product; keep the longer.
		za := [2]int32{max(a.zlo, s.lo), min(a.zhi, s.hi)}
		zb := [2]int32{max(b.zlo, s.lo), min(b.zhi, s.hi)}
		if zb[1]-zb[0] > za[1]-za[0] {
			za = zb
		}
		if za[0] >= za[1] {
			za = [2]int32{s.lo, s.lo}
		}
		s.zlo, s.zhi = za[0], za[1]
		row := m.cov[y*w : y*w+w]
		for _, e := range s.partial() {
			for x := e[0]; x < e[1]; x++ {
				row[x] = m.at(y, x) * o.at(y, x)
			}
		}
		m.spans[y] = s
	}
}

// fill computes the coverage in r of the path whose vertices verts are
// encoded as for the stencil shaders, offset by off.
func (m *coverMask) fill(r image.Rectangle, verts []byte, off f32.Point) {
	m.r = r
	w, h := r.Dx(), r.Dy()
	if n := w * (h + 1); cap(m.acc) < n {
		m.acc = make([]float32, n)
	} else {
		m.acc = m.acc[:n]
		clear(m.acc)
	}
	m.resize(r)
	clear(m.cov)
	ox := off.X - float32(r.Min.X)
	oy := off.Y - float32(r.Min.Y)
	bo := binary.LittleEndian
	for len(verts) >= vertStride*4 {
		v := verts[:vertStride]
		verts = verts[vertStride*4:]
		from := f32.Pt(math.Float32frombits(bo.Uint32(v[8:])), math.Float32frombits(bo.Uint32(v[12:])))
		ctrl := f32.Pt(math.Float32frombits(bo.Uint32(v[16:])), math.Float32frombits(bo.Uint32(v[20:])))
		to := f32.Pt(math.Float32frombits(bo.Uint32(v[24:])), math.Float32frombits(bo.Uint32(v[28:])))
		from = clampPt(from.Add(f32.Pt(ox, oy)))
		ctrl = clampPt(ctrl.Add(f32.Pt(ox, oy)))
		to = clampPt(to.Add(f32.Pt(ox, oy)))
		m.quad(from, ctrl, to, w, h)
	}
	for x := 0; x < w; x++ {
		var sum float32
		for y := 0; y < h; y++ {
			sum += m.acc[y*w+x]
			c := sum + m.cov[y*w+x]
			if c < 0 {
				c = -c
			}
			if c > 1 {
				c = 1
			}
			m.cov[y*w+x] = c
		}
	}
	for y := range m.spans {
		m.spans[y] = rowSpan(m.cov[y*w : y*w+w])
	}
}

// clampPt limits the coordinates of p to a range the arithmetic below
// handles; points far outside a mask affect it the same.
func clampPt(p f32.Point) f32.Point {
	const lim = 1 << 20
	c := func(v float32) float32 {
		if v != v {
			return 0
		}
		return min(max(v, -lim), lim)
	}
	return f32.Pt(c(p.X), c(p.Y))
}

func clamp01(v float32) float32 {
	if v != v {
		return 0
	}
	return min(max(v, 0), 1)
}

// quad adds the areas of a quadratic curve, whose control point lies
// between its ends horizontally, as stencil.frag computes them.
func (m *coverMask) quad(from, ctrl, to f32.Point, w, h int) {
	minx := min(from.X, ctrl.X, to.X)
	maxx := max(from.X, ctrl.X, to.X)
	miny := min(from.Y, ctrl.Y, to.Y)
	// The shaders draw the fragments whose centers lie in the bounds
	// of the curve, grown by a pixel.
	x0 := max(int(math.Ceil(float64(minx-1.5))), 0)
	x1 := min(int(math.Ceil(float64(maxx+0.5))), w)
	rowMin := int(math.Ceil(float64(miny - 1.5)))
	if rowMin >= h {
		return
	}
	increasing := to.X >= from.X
	left, right := from, to
	if !increasing {
		left, right = to, from
	}
	for px := x0; px < x1; px++ {
		cx := float32(px) + 0.5
		e0 := min(max(from.X-cx, -0.5), 0.5)
		e1 := min(max(to.X-cx, -0.5), 0.5)
		width := e1 - e0
		if width == 0 {
			continue
		}
		midx := (e0 + e1) * 0.5
		xx := midx - (left.X - cx)
		p1 := ctrl.Sub(left)
		v := right.Sub(ctrl)
		t := xx / (p1.X + float32(math.Sqrt(float64(p1.X*p1.X+(v.X-p1.X)*xx))))
		ya := left.Y + (ctrl.Y-left.Y)*t
		yb := ctrl.Y + (right.Y-ctrl.Y)*t
		y := ya + (yb-ya)*t
		dhx := p1.X + (v.X-p1.X)*t
		dhy := p1.Y + (v.Y-p1.Y)*t
		dy := dhy / dhx
		dy = float32(math.Abs(float64(dy * width)))
		half := dy * 0.5
		if half != half || half > 1<<20 {
			half = 1 << 20
		}
		// Rows whose pixels the line crosses, computed one by one;
		// the rows below are covered whole.
		r0 := max(int(math.Floor(float64(y-half-0.5))), rowMin, 0)
		r1 := int(math.Ceil(float64(y + half + 0.5)))
		r1 = max(r1, r0)
		for py := r0; py < min(r1, h); py++ {
			yr := y - (float32(py) + 0.5)
			sx := clamp01(dy*0.5 + yr + 0.5)
			sy := clamp01(-dy*0.5 + yr + 0.5)
			sz := clamp01((0.5-yr)/dy + 0.5)
			sw := clamp01((-0.5-yr)/dy + 0.5)
			area := 0.5 * (sz - sz*sy + 1 - sx + sx*sw) * width
			m.cov[py*w+px] += area
		}
		if r1 < h {
			m.acc[r1*w+px] += width
		}
	}
}

// coverStore keeps the coverage of the paths drawn lately, as the GPU
// renderer keeps them in its coverage atlas: a path that comes back with
// the same vertices at a whole-pixel offset covers the same pixels
// relative to that offset, so the text and outlines of a part drawn
// again need not be computed again.
type coverStore struct {
	mu      sync.Mutex
	entries map[uint64]*cpuCover
	// size is the number of coverage values kept.
	size int
}

type cpuCover struct {
	once sync.Once
	// rect is the area of the coverage, relative to the path's offset.
	rect image.Rectangle
	// cov holds the coverage in 255ths, a byte a pixel as in a GPU's
	// 8-bit coverage, which keeps four times as many paths.
	cov []uint8
	// spans holds the span of each row.
	spans []span
	// idle counts the frames since the entry was used.
	idle int
}

const (
	// coverIdleFramesCPU is how many frames a path's coverage is kept
	// unused.
	coverIdleFramesCPU = 120
	// coverStoreSize bounds the values kept, 8 MB of them.
	coverStoreSize = 8 << 20
	// coverMaxArea is the largest path kept.
	coverMaxArea = 1 << 20
)

// get returns the coverage of p, computing it if needed, or nil for a
// path that isn't kept.
func (s *coverStore) get(p *pathOp) *cpuCover {
	if p.content == 0 || p.off.X != float32(int(p.off.X)) || p.off.Y != float32(int(p.off.Y)) {
		return nil
	}
	b := p.bounds
	// Too large for a path that is kept, and for the integers below if a
	// transformation scales by far more than a screen.
	const far = 1 << 24
	if !(b.Min.X >= -far && b.Min.Y >= -far && b.Max.X <= far && b.Max.Y <= far) {
		return nil
	}
	rect := image.Rect(
		int(math.Floor(float64(b.Min.X)))-1, int(math.Floor(float64(b.Min.Y)))-1,
		int(math.Ceil(float64(b.Max.X)))+1, int(math.Ceil(float64(b.Max.Y)))+1,
	)
	area := rect.Dx() * rect.Dy()
	if rect.Empty() || area > coverMaxArea {
		return nil
	}
	s.mu.Lock()
	e := s.entries[p.content]
	if e == nil {
		if s.size+area > coverStoreSize {
			// Make room from what wasn't drawn in the last frames.
			for k, e := range s.entries {
				if e.idle > 1 {
					s.size -= e.rect.Dx() * e.rect.Dy()
					delete(s.entries, k)
				}
			}
		}
		if s.size+area > coverStoreSize {
			s.mu.Unlock()
			return nil
		}
		if s.entries == nil {
			s.entries = make(map[uint64]*cpuCover)
		}
		e = &cpuCover{rect: rect}
		s.entries[p.content] = e
		s.size += area
	}
	e.idle = 0
	s.mu.Unlock()
	if e.rect != rect {
		// Another path with the same hash; draw this one directly.
		return nil
	}
	e.once.Do(func() {
		m := scratchMasks.Get().(*coverMask)
		defer func() {
			// Keep the memory of small masks only, so that a large
			// path drawn once doesn't hold its masks.
			if cap(m.acc) <= scratchMaskMax {
				scratchMasks.Put(m)
			}
		}()
		// Coverage relative to the offset: the vertices are relative to
		// it, so draw them at the origin.
		m.fill(rect, p.pathVerts, f32.Point{})
		e.cov = make([]uint8, len(m.cov))
		for i, v := range m.cov {
			e.cov[i] = uint8(v*255 + 0.5)
		}
		w := rect.Dx()
		e.spans = make([]span, rect.Dy())
		for y := range e.spans {
			e.spans[y] = rowSpanBytes(e.cov[y*w : y*w+w])
		}
	})
	return e
}

// scratchMasks holds the masks paths are drawn in before their
// coverage is kept, so that a path seen for the first time, such as a
// clock's new time, allocates only what is kept.
var scratchMasks = sync.Pool{New: func() any { return new(coverMask) }}

// scratchMaskMax is the largest mask kept in scratchMasks, in pixels.
const scratchMaskMax = 128 << 10

// frame forgets the coverage of paths not drawn for a while.
func (s *coverStore) frame() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for k, e := range s.entries {
		e.idle++
		if e.idle > coverIdleFramesCPU {
			s.size -= e.rect.Dx() * e.rect.Dy()
			delete(s.entries, k)
		}
	}
}

// copyFrom sets the coverage of r to that of a kept path at offset off.
func (m *coverMask) copyFrom(r image.Rectangle, e *cpuCover, off f32.Point) {
	m.resize(r)
	w := int32(r.Dx())
	ew := e.rect.Dx()
	// Entry coordinates plus d are mask coordinates.
	dx := int32(e.rect.Min.X + int(off.X) - r.Min.X)
	dy := e.rect.Min.Y + int(off.Y) - r.Min.Y
	for y := range m.spans {
		ey := y - dy
		if ey < 0 || ey >= len(e.spans) {
			m.spans[y] = span{}
			continue
		}
		es := e.spans[ey]
		var s span
		s.lo = min(max(es.lo+dx, 0), w)
		s.hi = min(max(es.hi+dx, s.lo), w)
		s.flo = min(max(es.flo+dx, s.lo), s.hi)
		s.fhi = min(max(es.fhi+dx, s.flo), s.hi)
		s.zlo = min(max(es.zlo+dx, s.lo), s.hi)
		s.zhi = min(max(es.zhi+dx, s.zlo), s.hi)
		m.spans[y] = s
		src := e.cov[ey*ew:]
		dst := m.cov[y*int(w):]
		for _, p := range s.partial() {
			for x := p[0]; x < p[1]; x++ {
				dst[x] = coverageLevels[src[x-dx]]
			}
		}
	}
}

// coverageLevels maps a coverage byte to its value.
var coverageLevels = func() (l [256]float32) {
	for i := range l {
		l[i] = float32(i) / 255
	}
	return l
}()
