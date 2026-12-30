// SPDX-License-Identifier: Unlicense OR MIT

package gpu

import (
	"hash/maphash"
	"image"
	"math"
	"reflect"
	"slices"

	"github.com/Poseidoncode/loaves/gpu/internal/driver"
	"github.com/Poseidoncode/loaves/internal/customimg"
	"github.com/Poseidoncode/loaves/internal/dynimage"
	"github.com/Poseidoncode/loaves/internal/env"
	"github.com/Poseidoncode/loaves/internal/f32"
	"github.com/Poseidoncode/loaves/internal/f32color"
	"github.com/Poseidoncode/loaves/op"
)

// partialFrames draws only the part of a frame that changed since the
// last frame. The frame is drawn into a texture that keeps the last
// frame, and the texture is copied to the target, so the target's
// earlier content doesn't matter. Set LOAVES_NOPARTIAL=1 to draw every
// frame whole, for comparison.
var partialFrames = env.Get("NOPARTIAL") == ""

// partialCopy enables drawing in part for targets that don't keep an
// earlier frame, through a texture that keeps the last frame and is
// copied whole to the target. The copy costs about what a whole frame
// costs where the GPU is emulated, and saves little elsewhere, so it is
// off unless LOAVES_PARTIALCOPY=1.
func partialCopy() bool {
	return env.Get("PARTIALCOPY") != ""
}

// partialMaxShare is the share of the frame above which the whole frame
// is drawn: a large change gains little, and the bounds of several
// changes are joined into one rectangle.
const partialMaxShare = 0.6

// damageTracker compares each frame's drawing with the last frame's to
// find the area that changed.
type damageTracker struct {
	// valid is set when last holds the last frame and keep its pixels.
	valid      bool
	viewport   image.Point
	clearColor f32color.RGBA
	last, cur  []drawPrint
	// byHash finds the draws of the last frame with a given print.
	byHash map[uint64][]int
	// keep holds the last frame's pixels.
	keep driver.Texture
	// keepSize is the size of keep.
	keepSize image.Point
	// keepValid is set when keep holds the last frame.
	keepValid bool
	// frame is the area that changed in the last frame, if frameKnown.
	frame      image.Rectangle
	frameKnown bool
	// history holds the changed area of the last frames, the last
	// first.
	history []image.Rectangle
	// layerMix holds the mix of the opacity layers around each draw.
	layerMix []uint64
	// matched marks the draws of the last frame matched in diff.
	matched []bool
	// changed holds the bounds of the draws that diff found changed.
	changed []image.Rectangle
	// unique counts up for draws that count as changed in every frame.
	unique uint64
}

// drawPrint identifies one draw of a frame: what it draws and where.
type drawPrint struct {
	hash   uint64
	bounds image.Rectangle
}

var hashSeed = maphash.MakeSeed()

// partialHook, when set by a test, gets the region drawn in each frame
// that went through framePartial.
var partialHook func(region image.Rectangle)

func hashBytes(b []byte) uint64 {
	return maphash.Bytes(hashSeed, b)
}

// mix combines h with v (the finalizer of SplitMix64).
func mix(h, v uint64) uint64 {
	h ^= v + 0x9e3779b97f4a7c15 + (h << 6) + (h >> 2)
	h ^= h >> 30
	h *= 0xbf58476d1ce4e5b9
	h ^= h >> 27
	h *= 0x94d049bb133111eb
	h ^= h >> 31
	return h
}

func mixF(h uint64, v float32) uint64 {
	return mix(h, uint64(math.Float32bits(v)))
}

func mixRect(h uint64, r image.Rectangle) uint64 {
	h = mix(h, uint64(uint32(r.Min.X))|uint64(uint32(r.Min.Y))<<32)
	return mix(h, uint64(uint32(r.Max.X))|uint64(uint32(r.Max.Y))<<32)
}

// pathHash returns the print of the clip p, whose own shape has the
// print content.
func pathHash(p *pathOp, content uint64) uint64 {
	var h uint64 = 1
	if p.parent != nil {
		h = mix(h, p.parent.hash)
	}
	h = mix(h, content)
	h = mixF(h, p.bounds.Min.X)
	h = mixF(h, p.bounds.Min.Y)
	h = mixF(h, p.bounds.Max.X)
	h = mixF(h, p.bounds.Max.Y)
	h = mixF(h, p.off.X)
	h = mixF(h, p.off.Y)
	if p.rect {
		h = mix(h, 1)
	}
	return h
}

// printOf returns the print of a draw, or false for a draw whose
// pixels can change while its operations don't: images updated in
// place or drawn by the program.
func printOf(img *imageOp) (uint64, bool) {
	m := &img.material
	h := mix(2, uint64(m.material))
	h = mixRect(h, img.clip)
	h = mixF(h, m.opacity)
	switch m.material {
	case materialColor:
		h = mixF(h, m.color.R)
		h = mixF(h, m.color.G)
		h = mixF(h, m.color.B)
		h = mixF(h, m.color.A)
	case materialLinearGradient:
		for _, c := range [2]f32color.RGBA{m.color1, m.color2} {
			h = mixF(h, c.R)
			h = mixF(h, c.G)
			h = mixF(h, c.B)
			h = mixF(h, c.A)
		}
	case materialTexture:
		switch m.data.handle.(type) {
		case *dynimage.Image, *customimg.Image:
			return 0, false
		}
		v := reflect.ValueOf(m.data.handle)
		if !v.IsValid() || v.Kind() != reflect.Pointer {
			return 0, false
		}
		h = mix(h, uint64(v.Pointer()))
		h = mix(h, uint64(reflect.ValueOf(m.data.src).Pointer()))
		h = mix(h, uint64(m.data.filter))
	}
	if m.material != materialColor {
		a, b, c, d, e, f := m.uvTrans.Elems()
		for _, v := range [6]float32{a, b, c, d, e, f} {
			h = mixF(h, v)
		}
	}
	if img.path != nil {
		h = mix(h, img.path.hash)
	}
	return h, true
}

// prints sets t.cur to the prints of the collected frame's draws.
func (t *damageTracker) prints(d *drawOps) {
	t.cur = t.cur[:0]
	n := len(d.imageOps)
	t.layerMix = slices.Grow(t.layerMix[:0], n)[:n]
	clear(t.layerMix)
	for i, l := range d.layers {
		for j := l.opStart; j < l.opEnd && j < n; j++ {
			t.layerMix[j] = mix(mixF(t.layerMix[j], l.opacity), uint64(i))
		}
	}
	for i := range d.imageOps {
		img := &d.imageOps[i]
		h, ok := printOf(img)
		if !ok {
			t.unique++
			h = mix(3, t.unique)
		}
		h = mix(h, t.layerMix[i])
		t.cur = append(t.cur, drawPrint{hash: h, bounds: img.clip})
	}
}

// diff returns the bounds of the area that differs between the last
// frame's draws and the current frame's. A draw matches a draw of the
// last frame with the same print that comes after the last matched
// one, so draws that changed order count as changed.
func (t *damageTracker) diff() image.Rectangle {
	if t.byHash == nil {
		t.byHash = make(map[uint64][]int)
	}
	clear(t.byHash)
	for i, p := range t.last {
		t.byHash[p.hash] = append(t.byHash[p.hash], i)
	}
	t.matched = slices.Grow(t.matched[:0], len(t.last))[:len(t.last)]
	clear(t.matched)
	matched := t.matched
	var damage image.Rectangle
	t.changed = t.changed[:0]
	add := func(r image.Rectangle) {
		if r.Empty() {
			return
		}
		t.changed = append(t.changed, r)
		if damage.Empty() {
			damage = r
		} else {
			damage = damage.Union(r)
		}
	}
	lastIdx := -1
	for _, p := range t.cur {
		found := false
		cands := t.byHash[p.hash]
		for k, i := range cands {
			if i > lastIdx {
				matched[i] = true
				lastIdx = i
				t.byHash[p.hash] = cands[k+1:]
				found = true
				break
			}
		}
		if !found {
			add(p.bounds)
		}
	}
	for i, p := range t.last {
		if !matched[i] {
			add(p.bounds)
		}
	}
	return damage
}

// push adds the changed area of a frame to the history, and returns the
// history of the frames before it.
func (t *damageTracker) push(damage image.Rectangle) []image.Rectangle {
	if len(t.history) < historyLen {
		t.history = append(t.history, image.Rectangle{})
	}
	copy(t.history[1:], t.history)
	t.history[0] = damage
	return t.history[1:]
}

func (t *damageTracker) releaseKeep() {
	if t.keep != nil {
		t.keep.Release()
		t.keep = nil
	}
	t.keepSize = image.Point{}
	t.keepValid = false
}

func (t *damageTracker) release() {
	t.releaseKeep()
	t.valid = false
	t.history = t.history[:0]
}

// retainer is implemented by backends that can tell whether the frame
// they began draws into a buffer that holds the last frame.
type retainer interface {
	Retained() bool
}

// SetTargetAge tells how many frames ago the content of the next
// frame's target was drawn, as with EGL_EXT_buffer_age: 1 for the last
// frame, and 0 when it is unknown. The renderer then draws only the
// part of the target that differs. It applies to the next frame only.
func (g *gpu) SetTargetAge(age int) {
	g.targetAge = age
}

// Damage returns the area of the target that differs from the frame
// drawn before the last, in pixels with the origin at the top left, or
// false when that isn't known. The area is for telling the system what
// to show again, as with EGL_EXT_swap_buffers_with_damage or DXGI's
// Present1; it may be empty when nothing changed.
func (g *gpu) Damage() (image.Rectangle, bool) {
	return g.damage.frame, g.damage.frameKnown
}

// historyLen is the number of frames whose changes are kept, for
// targets that hold an older frame than the last.
const historyLen = 4

// framePartial draws the part of the collected frame that changed since
// the content of the buffer it draws into. That is the target itself
// when the backend or the target keeps an earlier frame, and otherwise
// a texture that keeps the last frame, which is then copied to the
// target.
func (g *gpu) framePartial(frameOps *op.Ops, target RenderTarget, viewport image.Point) error {
	t := &g.damage
	d := &g.drawOps
	age := g.targetAge
	g.targetAge = 0
	full := image.Rectangle{Max: viewport}
	// The area outside the change must be cleared with an opaque color
	// that is known, or the draws below would blend into stale pixels.
	if !d.clear || d.clearColor.A != 1 || viewport.X <= 0 || viewport.Y <= 0 {
		t.valid = false
		t.keepValid = false
		t.push(full)
		t.frame, t.frameKnown = full, true
		return g.frame(target)
	}
	clearColor := d.clearColor
	defFBO := g.ctx.BeginFrame(target, true, viewport)
	defer g.ctx.EndFrame()

	t.prints(d)
	damage := full
	if t.valid && t.viewport == viewport && t.clearColor == clearColor {
		damage = t.diff().Intersect(full)
	}
	t.last, t.cur = t.cur, t.last
	t.viewport = viewport
	t.clearColor = clearColor
	t.valid = true
	history := t.push(damage)
	t.frame, t.frameKnown = damage, true

	region := damage
	dst := defFBO
	copyDst := false
	r, ok := g.ctx.(retainer)
	switch {
	case ok && r.Retained():
		// The backend draws into a buffer of its own that holds the
		// last frame.
		t.releaseKeep()
	case age >= 1 && age-1 <= len(history):
		// The target holds the frame drawn age frames ago.
		for _, h := range history[:age-1] {
			region = region.Union(h)
		}
		t.releaseKeep()
	case !partialCopy():
		// Draw the frame whole into the target, as without partial
		// frames.
		t.releaseKeep()
		if partialHook != nil {
			partialHook(full)
		}
		return g.frameInto(defFBO)
	default:
		if t.keepSize != viewport {
			t.releaseKeep()
			tex, err := g.ctx.NewTexture(driver.TextureFormatSRGBA, viewport.X, viewport.Y,
				driver.FilterNearest, driver.FilterNearest, driver.BufferBindingFramebuffer|driver.BufferBindingTexture)
			if err == nil {
				t.keep = tex
				t.keepSize = viewport
			}
		}
		if t.keep != nil {
			dst = t.keep
			copyDst = true
			if !t.keepValid {
				region = full
			}
		} else {
			// Without a texture to keep the frame in, draw it whole.
			region = full
		}
	}
	t.keepValid = copyDst
	if share := float32(region.Dx()*region.Dy()) / float32(viewport.X*viewport.Y); share > partialMaxShare {
		region = full
	}
	if partialHook != nil {
		partialHook(region)
	}
	// Build the paths of the whole frame, which later frames use from
	// the cache, as they would when the frame is drawn whole.
	d.buildPaths(g.ctx)
	if !region.Empty() && region != full {
		d.reset(viewport)
		d.reader.Reset(&frameOps.Internal)
		d.collectOps(&d.reader, f32.FRect(region))
	}
	if region.Empty() {
		d.imageOps = d.imageOps[:0]
		d.layers = d.layers[:0]
		d.pathOps = d.pathOps[:0]
	} else {
		// Clear the region first: the draws don't cover all of it.
		fill := imageOp{
			clip: region,
			material: material{
				material: materialColor,
				color:    clearColor,
				opaque:   true,
				opacity:  1,
				uvTrans:  f32.AffineId(),
			},
		}
		d.imageOps = append(d.imageOps, imageOp{})
		copy(d.imageOps[1:], d.imageOps)
		d.imageOps[0] = fill
		for i := range d.layers {
			d.layers[i].opStart++
			d.layers[i].opEnd++
		}
	}
	d.clear = false
	g.frameKept(defFBO, dst, copyDst, viewport, clearColor)
	return nil
}

// frameKept draws the collected operations over what dst holds and, for
// a dst that is a texture of its own, copies dst into defFBO.
func (g *gpu) frameKept(defFBO, dst driver.Texture, copyDst bool, viewport image.Point, clearColor f32color.RGBA) {
	r := g.renderer
	r.batch.beginFrame()
	g.drawOps.buildPaths(g.ctx)
	for _, img := range g.drawOps.imageOps {
		expandPathOp(img.path, img.clip)
	}
	r.packStencils(&g.drawOps.pathOps)
	r.stencilClips(g.drawOps.pathCache, g.drawOps.pathOps)
	r.packIntersections(g.drawOps.imageOps)
	r.prepareIntersections(g.drawOps.imageOps)
	r.intersect(g.drawOps.imageOps)
	r.uploadImages(g.cache, g.drawOps.imageOps)
	r.prepareDrawOps(g.drawOps.imageOps)
	g.drawOps.layers = r.packLayers(g.drawOps.layers)
	r.drawLayers(g.drawOps.layers, g.drawOps.imageOps)
	if len(g.drawOps.imageOps) > 0 {
		if batchDraws {
			r.prepareBatch(copyDst, image.Point{}, viewport, g.drawOps.imageOps)
		}
		g.ctx.BeginRenderPass(dst, driver.LoadDesc{Action: driver.LoadActionKeep})
		g.ctx.Viewport(0, 0, viewport.X, viewport.Y)
		if batchDraws {
			r.drawBatched(copyDst, image.Point{}, viewport, g.drawOps.imageOps)
		} else {
			r.drawOps(copyDst, image.Point{}, viewport, g.drawOps.imageOps)
		}
		g.ctx.EndRenderPass()
	}
	if copyDst {
		g.ctx.PrepareTexture(dst)
		full := image.Rectangle{Max: viewport}
		uvScale, uvOffset := texSpaceTransform(f32.FRect(full), viewport)
		cp := imageOp{
			clip: full,
			material: material{
				material: materialTexture,
				tex:      dst,
				uvTrans:  f32.AffineId().Scale(f32.Point{}, uvScale).Offset(uvOffset),
				opacity:  1,
			},
		}
		g.ctx.BeginRenderPass(defFBO, driver.LoadDesc{Action: driver.LoadActionClear, ClearColor: clearColor})
		g.ctx.Viewport(0, 0, viewport.X, viewport.Y)
		var coverTex driver.Texture
		r.drawOp(false, image.Point{}, viewport, cp, &coverTex)
		g.ctx.EndRenderPass()
	}
	g.cache.frame()
	g.drawOps.pathCache.frame()
}

// damageRects groups the areas that diff found changed into at most max
// rectangles, for a renderer that can draw several: two things that
// change far apart, such as a control that lights up while another one
// fades, then don't make the whole space between them drawn again. It
// returns nil when one rectangle does about as well.
func (t *damageTracker) damageRects(union image.Rectangle, max int) []image.Rectangle {
	const maxChanged = 256
	if len(t.changed) < 2 || len(t.changed) > maxChanged {
		return nil
	}
	rs := append([]image.Rectangle(nil), t.changed...)
	area := func(r image.Rectangle) int { return r.Dx() * r.Dy() }
	// Merge rectangles that touch or nearly do, until none do.
	const near = 16
	for merged := true; merged; {
		merged = false
		for i := 0; i < len(rs); i++ {
			grown := rs[i].Inset(-near)
			for j := i + 1; j < len(rs); j++ {
				if grown.Overlaps(rs[j]) {
					rs[i] = rs[i].Union(rs[j])
					grown = rs[i].Inset(-near)
					rs[j] = rs[len(rs)-1]
					rs = rs[:len(rs)-1]
					j = i
					merged = true
				}
			}
		}
	}
	// Then merge the pairs that waste the fewest pixels, until few
	// enough are left.
	for len(rs) > max {
		bi, bj, best := 0, 1, -1
		for i := range rs {
			for j := i + 1; j < len(rs); j++ {
				c := area(rs[i].Union(rs[j])) - area(rs[i]) - area(rs[j])
				if best < 0 || c < best {
					bi, bj, best = i, j, c
				}
			}
		}
		rs[bi] = rs[bi].Union(rs[bj])
		rs[bj] = rs[len(rs)-1]
		rs = rs[:len(rs)-1]
	}
	sum := 0
	for _, r := range rs {
		sum += area(r)
	}
	// Each rectangle costs a pass over the frame's ops; take them only
	// when they save a good part of the union.
	if len(rs) < 2 || sum*4 > area(union)*3 {
		return nil
	}
	return rs
}
