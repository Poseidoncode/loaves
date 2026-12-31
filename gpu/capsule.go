// SPDX-License-Identifier: Unlicense OR MIT

package gpu

import (
	"encoding/binary"
	"math"
	"unsafe"

	"gioui.org/shader"

	"github.com/Poseidoncode/loaves/gpu/internal/driver"
	"github.com/Poseidoncode/loaves/gpu/internal/shaders"
	"github.com/Poseidoncode/loaves/internal/byteslice"
	"github.com/Poseidoncode/loaves/internal/env"
	"github.com/Poseidoncode/loaves/internal/f32"
	"github.com/Poseidoncode/loaves/internal/ops"
	"github.com/Poseidoncode/loaves/internal/scene"
)

// A stroke made only of lines is drawn as capsules: each line a quad
// whose fragments measure their distance to the line, written into the
// coverage atlas. Strokes have round caps and joins, so the capsules of
// a path's lines cover what its outline does; the CPU builds no
// outline. Joined lines split their join between them; other overlaps
// add up, as overlapping parts of an outline do, and the cover pass
// clamps coverage to 1.
//
// A capsule's vertices are laid out as a stencil vertex, with
//
//	Corner = capsuleCorner + 0 (start, right), 1 (end, right),
//	         2 (start, left) or 3 (end, left)
//	MaxY   = half the stroke width
//	From   = start of the line
//	To     = end of the line
//	Ctrl   = the angles of the lines that split the joins at the start
//	         and end (see encodeContour), or capsuleNoJoin
//
// Stencil corners are below capsuleCorner, which tells the two apart.

var useCapsules = env.Get("NOCAPSULES") == ""

const capsuleCorner = 1

// capsuleMinLines is the fewest lines a stroke has to be drawn as
// capsules. Where a join is too sharp to split, the two capsules'
// coverage adds up, so its partly covered pixels are a little dark.
// That is fine for the many short lines of a plotted polyline, which
// are where outlining costs; few-sided shapes keep the exact outline.
const capsuleMinLines = 8

// newCapsulePipeline returns the pipeline that draws capsules and its
// uniforms, or nil when the device can't, as Direct3D can't: there are
// no capsule shaders for it.
func newCapsulePipeline(ctx driver.Device) (*pipeline, *stencilUniforms) {
	if !useCapsules {
		return nil, nil
	}
	vsh, fsh, err := newShaders(ctx, shaders.Shader_capsule_vert, shaders.Shader_capsule_frag)
	if err != nil {
		return nil, nil
	}
	defer vsh.Release()
	defer fsh.Release()
	layout := driver.VertexLayout{
		Inputs: []driver.InputDesc{
			{Type: shader.DataTypeFloat, Size: 1, Offset: int(unsafe.Offsetof((*(*vertex)(nil)).Corner))},
			{Type: shader.DataTypeFloat, Size: 1, Offset: int(unsafe.Offsetof((*(*vertex)(nil)).MaxY))},
			{Type: shader.DataTypeFloat, Size: 2, Offset: int(unsafe.Offsetof((*(*vertex)(nil)).FromX))},
			{Type: shader.DataTypeFloat, Size: 2, Offset: int(unsafe.Offsetof((*(*vertex)(nil)).ToX))},
			{Type: shader.DataTypeFloat, Size: 2, Offset: int(unsafe.Offsetof((*(*vertex)(nil)).CtrlX))},
		},
		Stride: vertStride,
	}
	pipe, err := ctx.NewPipeline(driver.PipelineDesc{
		VertexShader:   vsh,
		FragmentShader: fsh,
		VertexLayout:   layout,
		BlendDesc: driver.BlendDesc{
			SrcFactor: driver.BlendFactorOne,
			DstFactor: driver.BlendFactorOne,
		},
		PixelFormat: driver.TextureFormatFloat,
		Topology:    driver.TopologyTriangles,
	})
	if err != nil {
		return nil, nil
	}
	u := new(stencilUniforms)
	return &pipeline{pipe, newUniformBuffer(ctx, byteslice.View(u))}, u
}

// capsuleScale returns how much tr scales lengths, if it scales them
// the same in every direction: a capsule stays a capsule.
func capsuleScale(tr f32.Affine2D) (float32, bool) {
	sx, hx, _, hy, sy, _ := tr.Elems()
	s := float32(math.Hypot(float64(sx), float64(hy)))
	if s == 0 {
		return 0, false
	}
	eps := s * 1e-5
	near := func(a, b float32) bool { return a-b <= eps && b-a <= eps }
	rot := near(sx, sy) && near(hx, -hy)
	flip := near(sx, -sy) && near(hx, hy)
	return s, rot || flip
}

// capsulePath reports whether the path in pathData has no curves and
// at least capsuleMinLines lines.
func capsulePath(pathData []byte) bool {
	if len(pathData) < capsuleMinLines*(scene.CommandSize+4) {
		return false
	}
	n := 0
	for ; len(pathData) >= scene.CommandSize+4; pathData = pathData[scene.CommandSize+4:] {
		switch ops.DecodeCommand(pathData[4:]).Op() {
		case scene.OpLine:
			n++
		case scene.OpGap:
		default:
			return false
		}
	}
	return n >= capsuleMinLines
}

// buildCapsules writes the capsules of the lines in pathData,
// transformed by tr, to the vertex cache, and their bounds to d.qs.
// Strokes skip gaps.
func (d *drawOps) buildCapsules(pathData []byte, tr f32.Affine2D, hw float32) {
	b := &d.qs.bounds
	segs := d.capSegs[:0]
	contour := uint32(0)
	flush := func() {
		d.encodeContour(segs, hw)
		segs = segs[:0]
	}
	for ; len(pathData) >= scene.CommandSize+4; pathData = pathData[scene.CommandSize+4:] {
		cmd := ops.DecodeCommand(pathData[4:])
		if cmd.Op() != scene.OpLine {
			continue
		}
		if c := binary.LittleEndian.Uint32(pathData); c != contour || len(segs) == 0 {
			flush()
			contour = c
		}
		from, to := scene.DecodeLine(cmd)
		from, to = tr.Transform(from), tr.Transform(to)
		if n := len(segs); n > 0 && segs[n-1][1] != from {
			// Not joined to the last line: a new run.
			flush()
		}
		if from == to && len(segs) > 0 {
			continue
		}
		segs = append(segs, [2]f32.Point{from, to})
		b.Min.X = min(b.Min.X, from.X, to.X)
		b.Min.Y = min(b.Min.Y, from.Y, to.Y)
		b.Max.X = max(b.Max.X, from.X, to.X)
		b.Max.Y = max(b.Max.Y, from.Y, to.Y)
	}
	flush()
	d.capSegs = segs
	if b.Min.X <= b.Max.X {
		// The coverage reaches half a pixel past the stroke.
		pad := hw + 0.5
		b.Min = b.Min.Sub(f32.Pt(pad, pad))
		b.Max = b.Max.Add(f32.Pt(pad, pad))
	}
}

// capsuleNoJoin marks a segment end without a neighbour.
const capsuleNoJoin = 5

// encodeContour encodes the capsules of a run of joined lines. Where
// two lines join, the line through the join halfway between their
// directions splits it, so that each pixel is the coverage of one of
// them, as an outline's would be, not of both added up.
func (d *drawOps) encodeContour(segs [][2]f32.Point, hw float32) {
	n := len(segs)
	if n == 0 {
		return
	}
	closed := n > 2 && segs[n-1][1] == segs[0][0]
	split := func(i, j int) float32 {
		// The angle of the sum of the directions of lines i and j.
		a, b := segs[i], segs[j]
		da, db := a[1].Sub(a[0]), b[1].Sub(b[0])
		la, lb := float32(math.Hypot(float64(da.X), float64(da.Y))), float32(math.Hypot(float64(db.X), float64(db.Y)))
		if la == 0 || lb == 0 {
			return capsuleNoJoin
		}
		ua, ub := da.Mul(1/la), db.Mul(1/lb)
		// The split line reaches tan(θ/2) times the quad's half width
		// along each line, θ the turn. Past half a line it would cut
		// into what the line alone covers: let such joins add up.
		cross := ua.X*ub.Y - ua.Y*ub.X
		dot := ua.X*ub.X + ua.Y*ub.Y
		if (hw+1)*abs32(cross) > 0.5*min(la, lb)*(1+dot) {
			return capsuleNoJoin
		}
		s := ua.Add(ub)
		return float32(math.Atan2(float64(s.Y), float64(s.X)))
	}
	prev := float32(capsuleNoJoin)
	if closed {
		prev = split(n-1, 0)
	}
	first := prev
	for i, sg := range segs {
		next := float32(capsuleNoJoin)
		switch {
		case i+1 < n:
			next = split(i, i+1)
		case closed:
			next = first
		}
		encodeCapsule(d.writeVertCache(vertStride*4), hw, sg[0], sg[1], prev, next)
		prev = next
	}
}

func encodeCapsule(data []byte, hw float32, from, to f32.Point, startJoin, endJoin float32) {
	bo := binary.LittleEndian
	data = data[:vertStride*4]
	v := data[:vertStride]
	bo.PutUint32(v[4:8], math.Float32bits(hw))
	bo.PutUint32(v[8:12], math.Float32bits(from.X))
	bo.PutUint32(v[12:16], math.Float32bits(from.Y))
	bo.PutUint32(v[16:20], math.Float32bits(startJoin))
	bo.PutUint32(v[20:24], math.Float32bits(endJoin))
	bo.PutUint32(v[24:28], math.Float32bits(to.X))
	bo.PutUint32(v[28:32], math.Float32bits(to.Y))
	for i := range 4 {
		w := data[i*vertStride : (i+1)*vertStride]
		if i > 0 {
			copy(w, v)
		}
		bo.PutUint32(w[0:4], math.Float32bits(capsuleCorner+float32(i)))
	}
}

// isCapsules reports whether verts are capsule vertices.
func isCapsules(verts []byte) bool {
	return len(verts) >= 4 && math.Float32frombits(binary.LittleEndian.Uint32(verts)) >= capsuleCorner
}

func abs32(v float32) float32 {
	return math.Float32frombits(math.Float32bits(v) &^ (1 << 31))
}
