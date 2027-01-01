// SPDX-License-Identifier: Unlicense OR MIT

package gpu

import (
	"errors"
	"image"
	"image/color"
	"math"
	"runtime"
	"strconv"
	"sync"

	"github.com/Poseidoncode/loaves/gpu/internal/driver"
	"github.com/Poseidoncode/loaves/internal/customimg"
	"github.com/Poseidoncode/loaves/internal/dynimage"
	"github.com/Poseidoncode/loaves/internal/env"
	"github.com/Poseidoncode/loaves/internal/f32"
	"github.com/Poseidoncode/loaves/internal/f32color"
	"github.com/Poseidoncode/loaves/op"
)

// cpuGPU draws frames with the CPU into an image, for machines without a
// GPU, where an emulated GPU costs more than drawing directly. It draws
// what the GPU renderer draws, computed the same way: coverage as the
// absolute sum of signed areas, colors blended as premultiplied linear
// values and stored as sRGB, gradients and images sampled as the
// shaders do. Like the GPU renderer, it draws only the part of a frame
// that changed, and its Damage method tells which part that was.
type cpuGPU struct {
	drawOps drawOps
	damage  damageTracker
	// print tells whether a frame is the same as the last, and
	// askedClear is the clear asked for the last frame.
	print      framePrint
	askedClear f32color.RGBA
	// last is the image of the last frame, which keeps its pixels.
	last *image.RGBA
	// workers draw bands of a frame at the same time.
	workers []*cpuWorker
	// dyn holds copies of the dynamic images drawn, kept up to date
	// through their records of changes.
	dynMu sync.Mutex
	dyn   map[*dynimage.Image]*dynCopy
	mips  mipCache
	// covers keeps the coverage of paths drawn lately.
	covers coverStore
	// regions holds the rectangles drawn in the last frame.
	regions []image.Rectangle
	// ops holds the ops as collected while a frame is drawn in parts.
	ops []imageOp
	// layers holds the images of opacity layers, by size.
	layers []*image.RGBA
}

// cpuWorker draws ops into a band of an image.
type cpuWorker struct {
	c *cpuGPU
	// masks holds coverage buffers for reuse.
	masks []*coverMask
	// cols holds the samples of a row of an image.
	cols []f32color.RGBA
	// opaque holds the opaque rectangles of the ops being drawn.
	opaque []occluder
	// bgra is set while drawing into an image with blue first.
	bgra bool
	// clear, if set, is the pixel the ops are drawn over.
	clear   bool
	clearPx [4]byte
}

// cpuMaxRegions is the most rectangles a frame is drawn in.
const cpuMaxRegions = 4

// cpuBandArea is the least number of pixels worth a band of its own.
const cpuBandArea = 128 * 128

type dynCopy struct {
	img  *image.RGBA
	seq  uint64
	used bool
}

func newCPU() *cpuGPU {
	c := &cpuGPU{}
	c.drawOps.pathCache = newOpCache()
	c.drawOps.cpuVerts = true
	n := min(runtime.GOMAXPROCS(0), 8)
	if v, err := strconv.Atoi(env.Get("CPUTHREADS")); err == nil && v > 0 {
		n = v
	}
	for range n {
		c.workers = append(c.workers, &cpuWorker{c: c})
	}
	return c
}

func (c *cpuGPU) Release() {
	c.drawOps.pathCache.release()
	c.print.reset()
}

func (c *cpuGPU) Clear(col color.NRGBA) {
	c.drawOps.clear = true
	c.drawOps.clearColor = f32color.LinearFromSRGB(col)
}

// Damage returns the area that changed in the last frame, as for the GPU
// renderer.
func (c *cpuGPU) Damage() (image.Rectangle, bool) {
	return c.damage.frame, c.damage.frameKnown
}

func (c *cpuGPU) Frame(frameOps *op.Ops, target RenderTarget, viewport image.Point) error {
	t, ok := target.(driver.CPURenderTarget)
	if !ok || t.Image == nil {
		return errors.New("gpu: the CPU renderer needs a CPURenderTarget")
	}
	dst := t.Image
	if dst.Rect.Min != (image.Point{}) {
		return errors.New("gpu: the CPU render target must start at the origin")
	}
	// Draw what fits of a viewport larger than the target, as when a
	// window grows before its image does.
	viewport = image.Pt(min(viewport.X, dst.Rect.Dx()), min(viewport.Y, dst.Rect.Dy()))
	full := image.Rectangle{Max: viewport}
	d := &c.drawOps
	// The clear asked for, before the ops can change it.
	asked := d.clearColor
	if !d.clear {
		asked = f32color.RGBA{}
	}
	if skipSameFrames {
		tr := &c.damage
		same := c.print.same(frameOps)
		if same && partialFrames && asked.A == 1 && tr.valid && tr.viewport == viewport && c.askedClear == asked && c.last == dst {
			// The window's image shows this frame already.
			skippedFrames.Add(1)
			d.clear = false
			tr.frame, tr.frameKnown = image.Rectangle{}, true
			c.regions = c.regions[:0]
			if partialHook != nil {
				partialHook(image.Rectangle{})
			}
			return nil
		}
	}
	c.askedClear = asked
	d.reset(viewport)
	d.collect(frameOps, viewport)
	clear, clearColor := d.clear, d.clearColor
	d.clear = false
	// Only a frame cleared with an opaque color can be drawn in part:
	// the clear covers what the draws below don't.
	opaque := clear && clearColor.A == 1
	tr := &c.damage
	tr.prints(d)
	damage := full
	if partialFrames && opaque && tr.valid && tr.viewport == viewport && tr.clearColor == clearColor && c.last == dst {
		damage = tr.diff().Intersect(full)
	}
	tr.last, tr.cur = tr.cur, tr.last
	tr.viewport = viewport
	tr.clearColor = clearColor
	tr.valid = opaque
	tr.frame, tr.frameKnown = damage, true
	c.last = dst
	region := damage
	c.regions = c.regions[:0]
	if region != full && !region.Empty() {
		for _, r := range tr.damageRects(region, cpuMaxRegions) {
			if r = r.Intersect(full); !r.Empty() {
				c.regions = append(c.regions, r)
			}
		}
	}
	// Drawing most of the frame in part costs more than drawing it
	// whole.
	drawn := region.Dx() * region.Dy()
	if len(c.regions) > 0 {
		drawn = 0
		for _, r := range c.regions {
			drawn += r.Dx() * r.Dy()
		}
	}
	if float32(drawn)/float32(viewport.X*viewport.Y) > partialMaxShare {
		region = full
		c.regions = c.regions[:0]
	}
	if len(c.regions) == 0 && !region.Empty() {
		c.regions = append(c.regions, region)
	}
	if partialHook != nil {
		partialHook(region)
	}
	defer c.endFrame()
	// The ops collected for the whole frame draw each part, limited to
	// it, without collecting them again. Drawing the layers changes
	// their ops, so each later part starts from the ops as collected.
	if len(c.regions) > 1 {
		c.ops = append(c.ops[:0], d.imageOps...)
	}
	for i, r := range c.regions {
		if i > 0 {
			copy(d.imageOps, c.ops)
		}
		c.drawLayers(r)
		cc := clearColor
		if t.BGRA {
			cc = swapRB(cc)
		}
		px := [4]byte{encodeSRGB(cc.R), encodeSRGB(cc.G), encodeSRGB(cc.B), encodeAlpha(cc.A)}
		for _, w := range c.workers {
			w.clear, w.clearPx = clear, px
		}
		c.drawImageOps(dst, image.Point{}, r, d.imageOps, t.BGRA)
		for _, w := range c.workers {
			w.clear = false
		}
	}
	return nil
}

// DamageRects returns the rectangles drawn in the last frame, which
// together cover what changed.
func (c *cpuGPU) DamageRects() []image.Rectangle {
	return c.regions
}

func (c *cpuGPU) endFrame() {
	c.drawOps.pathCache.frame()
	c.covers.frame()
	c.mips.frame()
	for k, v := range c.dyn {
		if !v.used {
			delete(c.dyn, k)
			continue
		}
		v.used = false
	}
}

// drawLayers draws the opacity layers into images, innermost first, and
// replaces each layer's ops with one op that draws its image.
func (c *cpuGPU) drawLayers(limit image.Rectangle) {
	d := &c.drawOps
	for i := len(d.layers) - 1; i >= 0; i-- {
		l := d.layers[i]
		if l.opEnd <= l.opStart {
			// Nothing of the layer is drawn.
			continue
		}
		if separateOps(d.imageOps[l.opStart:l.opEnd]) {
			// Ops that don't overlap look the same drawn with the layer's
			// opacity each as drawn into the layer, which is then drawn
			// with its opacity; that saves the layer's image.
			for k := l.opStart; k < l.opEnd; k++ {
				d.imageOps[k].material.opacity *= l.opacity
			}
			continue
		}
		buf := c.layerImage(len(d.layers)-1-i, l.clip.Size())
		c.drawImageOps(buf, l.clip.Min, l.clip.Intersect(limit), d.imageOps[l.opStart:l.opEnd], false)
		d.imageOps[l.opStart] = imageOp{
			clip: l.clip,
			material: material{
				material: materialTexture,
				opacity:  l.opacity,
				uvTrans:  f32.AffineId(),
				data:     imageOpData{src: buf, filter: filterNearest},
			},
			layerOps: l.opEnd - l.opStart - 1,
		}
	}
}

// separateOps reports whether ops draw where none of the others do,
// with no layers among them.
func separateOps(ops []imageOp) bool {
	const max = 32
	if len(ops) > max {
		return false
	}
	for i := range ops {
		if ops[i].layerOps != 0 {
			return false
		}
		for j := i + 1; j < len(ops); j++ {
			if ops[i].clip.Overlaps(ops[j].clip) {
				return false
			}
		}
	}
	return true
}

// layerImage returns a transparent image of size sz for the i'th layer.
func (c *cpuGPU) layerImage(i int, sz image.Point) *image.RGBA {
	for len(c.layers) <= i {
		c.layers = append(c.layers, nil)
	}
	img := c.layers[i]
	if img == nil || img.Rect.Dx() < sz.X || img.Rect.Dy() < sz.Y {
		img = image.NewRGBA(image.Rectangle{Max: sz})
		c.layers[i] = img
	} else {
		img = img.SubImage(image.Rectangle{Max: sz}).(*image.RGBA)
		for y := 0; y < sz.Y; y++ {
			clear(img.Pix[y*img.Stride : y*img.Stride+sz.X*4])
		}
	}
	return img
}

// drawImageOps draws ops into dst, whose top left pixel is at origin in
// frame coordinates, inside limit; a large limit is split in bands drawn
// at the same time. bgra tells that dst has blue first; layers, drawn
// as images, never do.
func (c *cpuGPU) drawImageOps(dst *image.RGBA, origin image.Point, limit image.Rectangle, ops []imageOp, bgra bool) {
	for _, w := range c.workers {
		w.bgra = bgra
	}
	limit = limit.Intersect(dst.Rect.Sub(dst.Rect.Min).Add(origin))
	n := min(len(c.workers), limit.Dx()*limit.Dy()/cpuBandArea, limit.Dy())
	if n <= 1 {
		c.workers[0].drawImageOps(dst, origin, limit, ops)
		return
	}
	var wg sync.WaitGroup
	h := (limit.Dy() + n - 1) / n
	for i := range n {
		band := limit
		band.Min.Y = limit.Min.Y + i*h
		band.Max.Y = min(band.Min.Y+h, limit.Max.Y)
		if band.Empty() {
			continue
		}
		w := c.workers[i]
		wg.Go(func() { w.drawImageOps(dst, origin, band, ops) })
	}
	wg.Wait()
}

func (c *cpuWorker) drawImageOps(dst *image.RGBA, origin image.Point, limit image.Rectangle, ops []imageOp) {
	// Opaque rectangles drawn later hide what they cover, such as the
	// middle of a shadow under its card: leave that out.
	c.opaque = c.opaque[:0]
	for i := 0; i < len(ops); i++ {
		if r := ops[i].clip.Intersect(limit); !r.Empty() && opaqueRect(&ops[i]) {
			c.opaque = append(c.opaque, occluder{i, r})
		}
		i += ops[i].layerOps
	}
	if c.clear {
		// The clear is under every op: leave out what an opaque one
		// covers, such as a window's background.
		if r := visible(limit, c.opaque); !r.Empty() {
			setRect(dst, origin, r, c.clearPx)
		}
	}
	k := 0
	for i := 0; i < len(ops); i++ {
		for k < len(c.opaque) && c.opaque[k].op <= i {
			k++
		}
		vis := visible(ops[i].clip.Intersect(limit), c.opaque[k:])
		if !vis.Empty() {
			c.drawImageOp(dst, origin, vis, &ops[i])
		}
		i += ops[i].layerOps
	}
}

// occluder is an opaque rectangle that ops[op] draws.
type occluder struct {
	op int
	r  image.Rectangle
}

// opaqueRect reports whether img covers every pixel of its clip with
// an opaque color.
func opaqueRect(img *imageOp) bool {
	if img.layerOps != 0 || img.material.material != materialColor {
		return false
	}
	if img.material.color.A*img.material.opacity < 1 {
		return false
	}
	for p := img.path; p != nil; p = p.parent {
		if p.path {
			return false
		}
	}
	return true
}

// visible shrinks r by the occluders that cover a whole side of it, as
// far as it stays a rectangle.
func visible(r image.Rectangle, occ []occluder) image.Rectangle {
	for changed := true; changed && !r.Empty(); {
		changed = false
		for _, o := range occ {
			q := o.r
			if !q.Overlaps(r) {
				continue
			}
			if q.Min.X <= r.Min.X && q.Max.X >= r.Max.X {
				// Covers r across: cut its top or bottom.
				switch {
				case q.Min.Y <= r.Min.Y && q.Max.Y >= r.Max.Y:
					return image.Rectangle{}
				case q.Min.Y <= r.Min.Y:
					r.Min.Y = q.Max.Y
					changed = true
				case q.Max.Y >= r.Max.Y:
					r.Max.Y = q.Min.Y
					changed = true
				}
			} else if q.Min.Y <= r.Min.Y && q.Max.Y >= r.Max.Y {
				// Covers r down: cut its left or right.
				switch {
				case q.Min.X <= r.Min.X:
					r.Min.X = q.Max.X
					changed = true
				case q.Max.X >= r.Max.X:
					r.Max.X = q.Min.X
					changed = true
				}
			}
			if r.Empty() {
				return image.Rectangle{}
			}
		}
	}
	return r
}

func (c *cpuWorker) drawImageOp(dst *image.RGBA, origin image.Point, limit image.Rectangle, img *imageOp) {
	r := img.clip.Intersect(limit).Intersect(dst.Rect.Sub(dst.Rect.Min).Add(origin))
	if r.Empty() {
		return
	}
	cov := c.coverage(img.path, r)
	m := &img.material
	switch m.material {
	case materialColor:
		col := c.order(scale(m.color, m.opacity))
		if cov == nil {
			fillRect(dst, origin, r, col)
			return
		}
		blendSolid(dst, origin, r, cov, col)
	case materialLinearGradient:
		c1, c2 := c.order(scale(m.color1, m.opacity)), c.order(scale(m.color2, m.opacity))
		ut := newUVMapper(img.clip, m.uvTrans)
		blendSpan(dst, origin, r, cov, func(x, y int) f32color.RGBA {
			u, _ := ut.at(x, y)
			t := min(max(u, 0), 1)
			return lerpRGBA(c1, c2, t)
		})
	case materialTexture:
		src := c.c.imageSource(m.data)
		if src == nil {
			return
		}
		ut := newUVMapper(img.clip, m.uvTrans)
		s := newSampler(&c.c.mips, src, m.data.filter, ut)
		// A part of an image whose texels repeat along u or v, as the
		// stretched edges of a nine-patch, looks the same at every u or v
		// there: sample it once per row, or once per column.
		fixU, fixV, uc, vc := s.constantAxes(ut, r)
		lastU, lastV := float32(math.NaN()), float32(math.NaN())
		var last f32color.RGBA
		var colCache []f32color.RGBA
		if fixV {
			// Every row samples the same colors: sample them first.
			colCache = c.colCache(r.Dx())
			for x := r.Min.X; x < r.Max.X; x++ {
				u, _ := ut.at(x, r.Min.Y)
				if fixU {
					u = uc
				}
				if u != lastU {
					lastU = u
					last = c.order(scale(s.sample(u, vc), m.opacity))
				}
				colCache[x-r.Min.X] = last
			}
		}
		blendSpan(dst, origin, r, cov, func(x, y int) f32color.RGBA {
			if fixV {
				return colCache[x-r.Min.X]
			}
			u, v := ut.at(x, y)
			if fixU {
				u = uc
			}
			if u != lastU || v != lastV {
				lastU, lastV = u, v
				last = c.order(scale(s.sample(u, v), m.opacity))
			}
			return last
		})
	}
}

// imageSource returns the pixels of an image op, or nil for an image
// the CPU can't draw.
func (c *cpuGPU) imageSource(data imageOpData) *image.RGBA {
	switch h := data.handle.(type) {
	case *customimg.Image:
		// Drawn by the program with a GPU device, which there isn't.
		return nil
	case *dynimage.Image:
		c.dynMu.Lock()
		defer c.dynMu.Unlock()
		if c.dyn == nil {
			c.dyn = make(map[*dynimage.Image]*dynCopy)
		}
		dc := c.dyn[h]
		if dc == nil {
			dc = &dynCopy{img: image.NewRGBA(h.Pixels().Rect)}
			c.dyn[h] = dc
		}
		dc.used = true
		dc.seq = h.Sync(dc.seq, func(r image.Rectangle, src *image.RGBA) {
			for y := r.Min.Y; y < r.Max.Y; y++ {
				o := src.PixOffset(r.Min.X, y)
				copy(dc.img.Pix[dc.img.PixOffset(r.Min.X, y):], src.Pix[o:o+r.Dx()*4])
			}
		})
		return dc.img
	}
	return data.src
}

// coverage returns the coverage of the clip paths of p in r, or nil
// where every pixel is covered.
// colCache returns a buffer of n colors for the samples of a row.
func (c *cpuWorker) colCache(n int) []f32color.RGBA {
	if cap(c.cols) < n {
		c.cols = make([]f32color.RGBA, n)
	}
	return c.cols[:n]
}

func (c *cpuWorker) coverage(p *pathOp, r image.Rectangle) *coverMask {
	var cov *coverMask
	mi := 0
	for ; p != nil; p = p.parent {
		if !p.path {
			continue
		}
		for len(c.masks) <= mi {
			c.masks = append(c.masks, new(coverMask))
		}
		m := c.masks[mi]
		mi++
		if e := c.c.covers.get(p); e != nil {
			m.copyFrom(r, e, p.off)
		} else {
			m.fill(r, p.pathVerts, p.off)
		}
		if cov == nil {
			// The first mask is the coverage, which the others scale.
			cov = m
			continue
		}
		cov.mul(m)
	}
	return cov
}

// uvMapper maps pixels to the coordinates of a material, as the vertex
// shaders do: (0, 0) and (1, 1) at the corners of the clip, transformed
// by the material's uv transform.
type uvMapper struct {
	clip image.Rectangle
	t    f32.Affine2D
	// u and v at the center of the clip's top left pixel, and their
	// steps along x and y.
	u0, v0, dux, dvx, duy, dvy float32
}

func newUVMapper(clip image.Rectangle, t f32.Affine2D) uvMapper {
	w, h := float32(clip.Dx()), float32(clip.Dy())
	a, b, cc, d, e, f := t.Elems()
	// uv = t·(px/w, py/h), for px, py relative to the clip.
	return uvMapper{
		clip: clip,
		t:    t,
		u0:   a*0.5/w + b*0.5/h + cc,
		v0:   d*0.5/w + e*0.5/h + f,
		dux:  a / w,
		dvx:  d / w,
		duy:  b / h,
		dvy:  e / h,
	}
}

func (m *uvMapper) at(x, y int) (float32, float32) {
	px := float32(x - m.clip.Min.X)
	py := float32(y - m.clip.Min.Y)
	return m.u0 + px*m.dux + py*m.duy, m.v0 + px*m.dvx + py*m.dvy
}

// blendSpan blends colors over dst in r, where shade gives the color of
// each pixel and cov, if not nil, its coverage.
func blendSpan(dst *image.RGBA, origin image.Point, r image.Rectangle, cov *coverMask, shade func(x, y int) f32color.RGBA) {
	w := r.Dx()
	b := spanBlender{shade: shade, lastCov: -1}
	for y := r.Min.Y; y < r.Max.Y; y++ {
		o := (y-origin.Y)*dst.Stride + (r.Min.X-origin.X)*4
		row := dst.Pix[o : o+w*4]
		if cov == nil {
			b.run(row, nil, r.Min.X, y, 0, int32(w))
			continue
		}
		s := cov.spans[y-r.Min.Y]
		crow := cov.cov[(y-r.Min.Y)*w : (y-r.Min.Y)*w+w]
		for _, p := range s.partial() {
			b.run(row, crow, r.Min.X, y, p[0], p[1])
		}
		b.run(row, nil, r.Min.X, y, s.flo, s.fhi)
	}
}

// spanBlender blends the colors of a shade over runs of pixels.
type spanBlender struct {
	shade func(x, y int) f32color.RGBA
	// Runs of the same pixel, color and coverage blend to the same
	// result.
	lastIn, lastOut [4]byte
	lastCol         f32color.RGBA
	lastCov         float32
}

// run blends pixels from to to of row y, whose first is at x0, with the
// coverage in crow, or covered whole for a nil crow.
func (b *spanBlender) run(row []byte, crow []float32, x0, y int, from, to int32) {
	for i := from; i < to; i++ {
		cv := float32(1)
		if crow != nil {
			cv = crow[i]
			if cv <= 0 {
				continue
			}
		}
		col := b.shade(x0+int(i), y)
		p := (*[4]byte)(row[i*4:])
		in := *p
		if in == b.lastIn && cv == b.lastCov && col == b.lastCol {
			*p = b.lastOut
			continue
		}
		blendPixel(p[:], col, cv)
		b.lastIn, b.lastCov, b.lastCol, b.lastOut = in, cv, col, *p
	}
}

// blendPixel blends col with coverage cov over the sRGB pixel p.
func blendPixel(p []byte, col f32color.RGBA, cov float32) {
	sa := col.A * cov
	if sa <= 0 && col.R == 0 && col.G == 0 && col.B == 0 {
		return
	}
	inv := 1 - sa
	lut := &srgbToLinear
	r := col.R*cov + lut[p[0]]*inv
	g := col.G*cov + lut[p[1]]*inv
	b := col.B*cov + lut[p[2]]*inv
	a := sa + float32(p[3])*(1.0/255)*inv
	p[0] = encodeSRGB(r)
	p[1] = encodeSRGB(g)
	p[2] = encodeSRGB(b)
	p[3] = encodeAlpha(a)
}

// fillRect fills r of dst with col blended over it, or with col itself
// where col is opaque.
func fillRect(dst *image.RGBA, origin image.Point, r image.Rectangle, col f32color.RGBA) {
	w := r.Dx()
	if col.A >= 1 {
		px := [4]byte{encodeSRGB(col.R), encodeSRGB(col.G), encodeSRGB(col.B), 255}
		for y := r.Min.Y; y < r.Max.Y; y++ {
			o := (y-origin.Y)*dst.Stride + (r.Min.X-origin.X)*4
			setPixels(dst.Pix[o:o+w*4], px)
		}
		return
	}
	blendSolid(dst, origin, r, nil, col)
}

// setPixels sets every pixel of row to px.
func setPixels(row []byte, px [4]byte) {
	n := len(row) / 4
	if n <= 32 {
		for i := 0; i < n; i++ {
			*(*[4]byte)(row[i*4:]) = px
		}
		return
	}
	copy(row, px[:])
	for n := 4; n < len(row); n *= 2 {
		copy(row[n:], row[:n])
	}
}

// blendSolid blends col, with coverage cov if not nil, over dst in r.
func blendSolid(dst *image.RGBA, origin image.Point, r image.Rectangle, cov *coverMask, col f32color.RGBA) {
	w := r.Dx()
	b := solidBlender{
		col:     col,
		px:      [4]byte{encodeSRGB(col.R), encodeSRGB(col.G), encodeSRGB(col.B), encodeAlpha(col.A)},
		opaque:  col.A >= 1,
		lastCov: -1,
	}
	for y := r.Min.Y; y < r.Max.Y; y++ {
		o := (y-origin.Y)*dst.Stride + (r.Min.X-origin.X)*4
		row := dst.Pix[o : o+w*4]
		if cov == nil {
			b.full(row, 0, int32(w))
			continue
		}
		s := cov.spans[y-r.Min.Y]
		crow := cov.cov[(y-r.Min.Y)*w : (y-r.Min.Y)*w+w]
		for _, p := range s.partial() {
			b.partial(row, crow, p[0], p[1])
		}
		b.full(row, s.flo, s.fhi)
	}
}

// solidBlender blends a color over runs of pixels.
type solidBlender struct {
	col f32color.RGBA
	// px is col as a pixel, for opaque col.
	px     [4]byte
	opaque bool
	// Runs of the same pixel under the same coverage, as on a plain
	// background, blend to the same result.
	lastIn, lastOut [4]byte
	lastCov         float32
}

// full blends the color over pixels from to to of row, covered whole.
func (b *solidBlender) full(row []byte, from, to int32) {
	if from >= to {
		return
	}
	if b.opaque {
		setPixels(row[from*4:to*4], b.px)
		return
	}
	for i := from; i < to; i++ {
		b.blend((*[4]byte)(row[i*4:]), 1)
	}
}

// partial blends the color over pixels from to to of row, with the
// coverage in crow.
func (b *solidBlender) partial(row []byte, crow []float32, from, to int32) {
	for i := from; i < to; i++ {
		cv := crow[i]
		if cv <= 0 {
			continue
		}
		p := (*[4]byte)(row[i*4:])
		if b.opaque && cv >= 1 {
			*p = b.px
			continue
		}
		b.blend(p, cv)
	}
}

func (b *solidBlender) blend(p *[4]byte, cv float32) {
	in := *p
	if in == b.lastIn && cv == b.lastCov {
		*p = b.lastOut
		return
	}
	blendPixel(p[:], b.col, cv)
	b.lastIn, b.lastCov, b.lastOut = in, cv, *p
}

// setRect sets the pixels of r in dst, whose top left pixel is at
// origin, to px.
func setRect(dst *image.RGBA, origin image.Point, r image.Rectangle, px [4]byte) {
	w := r.Dx()
	for y := r.Min.Y; y < r.Max.Y; y++ {
		o := (y-origin.Y)*dst.Stride + (r.Min.X-origin.X)*4
		setPixels(dst.Pix[o:o+w*4], px)
	}
}

// order puts col in the order of the image being drawn.
func (c *cpuWorker) order(col f32color.RGBA) f32color.RGBA {
	if c.bgra {
		return swapRB(col)
	}
	return col
}

func swapRB(c f32color.RGBA) f32color.RGBA {
	c.R, c.B = c.B, c.R
	return c
}

func scale(c f32color.RGBA, s float32) f32color.RGBA {
	return f32color.RGBA{R: c.R * s, G: c.G * s, B: c.B * s, A: c.A * s}
}

func lerpRGBA(a, b f32color.RGBA, t float32) f32color.RGBA {
	return f32color.RGBA{
		R: a.R + (b.R-a.R)*t,
		G: a.G + (b.G-a.G)*t,
		B: a.B + (b.B-a.B)*t,
		A: a.A + (b.A-a.A)*t,
	}
}

// sampler samples an image as a texture: clamped to its edges, with
// bilinear filtering over a mipmap chain like FilterLinearMipmapLinear,
// or the nearest texel.
type sampler struct {
	src     *image.RGBA
	nearest bool
	w, h    int
	// lod is the mipmap level of detail, constant over an op since its
	// transform is affine.
	lod  float32
	mips []*mipLevel
}

type mipLevel struct {
	w, h int
	// pix holds premultiplied linear colors.
	pix []f32color.RGBA
}

func newSampler(mips *mipCache, src *image.RGBA, filter byte, ut uvMapper) *sampler {
	b := src.Bounds()
	s := &sampler{src: src, nearest: filter == filterNearest, w: b.Dx(), h: b.Dy()}
	if !s.nearest {
		// Texels per pixel along each axis.
		tx := float32(math.Hypot(float64(ut.dux*float32(s.w)), float64(ut.dvx*float32(s.h))))
		ty := float32(math.Hypot(float64(ut.duy*float32(s.w)), float64(ut.dvy*float32(s.h))))
		rho := max(tx, ty)
		// GPUs keep the level of detail to a few bits of fraction; a
		// level a hair above 0, as rounding gives an image drawn at its
		// size, samples as level 0.
		if lod := float32(math.Log2(float64(rho))); lod >= 1.0/256 {
			// No image has more levels; an image shrunk to nothing
			// would have infinitely many.
			s.lod = min(lod, 32)
			s.mips = mips.chain(src, s.lod)
		}
	}
	return s
}

// constantAxes reports whether the texels that r samples repeat along
// u, or along v, so that the samples in r don't depend on that
// coordinate, and the coordinates to sample them at instead.
func (s *sampler) constantAxes(ut uvMapper, r image.Rectangle) (fixU, fixV bool, uc, vc float32) {
	if s.lod > 0 || s.w*s.h == 0 {
		return false, false, 0, 0
	}
	// The texture coordinates of r's corners, whose range covers r's
	// since the mapping is affine.
	umin, vmin := float32(math.Inf(1)), float32(math.Inf(1))
	umax, vmax := float32(math.Inf(-1)), float32(math.Inf(-1))
	for _, p := range [4]image.Point{r.Min, {r.Max.X - 1, r.Min.Y}, {r.Min.X, r.Max.Y - 1}, r.Max.Sub(image.Pt(1, 1))} {
		u, v := ut.at(p.X, p.Y)
		umin, umax = min(umin, u), max(umax, u)
		vmin, vmax = min(vmin, v), max(vmax, v)
	}
	// The texels that bilinear or nearest sampling reads there.
	tx0 := clampInt(int(math.Floor(float64(umin*float32(s.w)-0.5))), 0, s.w-1)
	tx1 := clampInt(int(math.Floor(float64(umax*float32(s.w)+0.5))), 0, s.w-1)
	ty0 := clampInt(int(math.Floor(float64(vmin*float32(s.h)-0.5))), 0, s.h-1)
	ty1 := clampInt(int(math.Floor(float64(vmax*float32(s.h)+0.5))), 0, s.h-1)
	const maxSpan = 4
	src, b := s.src, s.src.Rect
	texel := func(x, y int) [4]byte {
		o := src.PixOffset(b.Min.X+x, b.Min.Y+y)
		return [4]byte(src.Pix[o : o+4])
	}
	if tx1-tx0 < maxSpan {
		fixU = true
		for y := ty0; y <= ty1 && fixU; y++ {
			t := texel(tx0, y)
			for x := tx0 + 1; x <= tx1; x++ {
				if texel(x, y) != t {
					fixU = false
					break
				}
			}
		}
	}
	if ty1-ty0 < maxSpan {
		fixV = true
		for x := tx0; x <= tx1 && fixV; x++ {
			t := texel(x, ty0)
			for y := ty0 + 1; y <= ty1; y++ {
				if texel(x, y) != t {
					fixV = false
					break
				}
			}
		}
	}
	return fixU, fixV, (umin + umax) / 2, (vmin + vmax) / 2
}

// mipCache keeps the mipmap levels of the images drawn smaller than
// their size, as the GPU renderer keeps their textures.
type mipCache struct {
	mu      sync.Mutex
	entries map[*image.RGBA]*mipEntry
}

type mipEntry struct {
	gen   []byte
	chain []*mipLevel
	// idle counts the frames since the entry was used.
	idle int
}

// mipIdleFrames is how many frames an image's levels are kept unused.
const mipIdleFrames = 120

// frame forgets the levels of images not drawn for a while.
func (m *mipCache) frame() {
	m.mu.Lock()
	defer m.mu.Unlock()
	for k, e := range m.entries {
		e.idle++
		if e.idle > mipIdleFrames {
			delete(m.entries, k)
		}
	}
}

// chain returns the mipmap levels of src, from level 1, down to at
// least lod.
func (m *mipCache) chain(src *image.RGBA, lod float32) []*mipLevel {
	m.mu.Lock()
	defer m.mu.Unlock()
	need := int(math.Ceil(float64(lod)))
	if len(src.Pix) == 0 {
		return nil
	}
	if m.entries == nil {
		m.entries = make(map[*image.RGBA]*mipEntry)
	}
	e := m.entries[src]
	if e == nil || len(e.gen) != len(src.Pix) || &e.gen[0] != &src.Pix[0] {
		e = &mipEntry{gen: src.Pix}
		m.entries[src] = e
	}
	e.idle = 0
	chain := e.chain
	b := src.Bounds()
	for len(chain) < need {
		var prev *mipLevel
		if len(chain) == 0 {
			prev = &mipLevel{w: b.Dx(), h: b.Dy(), pix: make([]f32color.RGBA, b.Dx()*b.Dy())}
			for y := 0; y < prev.h; y++ {
				for x := 0; x < prev.w; x++ {
					prev.pix[y*prev.w+x] = texel(src, b.Min.X+x, b.Min.Y+y)
				}
			}
		} else {
			prev = chain[len(chain)-1]
		}
		if prev.w == 1 && prev.h == 1 {
			break
		}
		l := &mipLevel{w: max(prev.w/2, 1), h: max(prev.h/2, 1)}
		l.pix = make([]f32color.RGBA, l.w*l.h)
		for y := 0; y < l.h; y++ {
			for x := 0; x < l.w; x++ {
				var sum f32color.RGBA
				n := float32(0)
				for dy := 0; dy < 2; dy++ {
					for dx := 0; dx < 2; dx++ {
						sx, sy := min(2*x+dx, prev.w-1), min(2*y+dy, prev.h-1)
						p := prev.pix[sy*prev.w+sx]
						sum.R += p.R
						sum.G += p.G
						sum.B += p.B
						sum.A += p.A
						n++
					}
				}
				l.pix[y*l.w+x] = scale(sum, 1/n)
			}
		}
		chain = append(chain, l)
	}
	e.chain = chain
	return chain
}

// texel returns the premultiplied linear color of a pixel of src.
func texel(src *image.RGBA, x, y int) f32color.RGBA {
	o := src.PixOffset(x, y)
	p := src.Pix[o : o+4]
	return f32color.RGBA{R: srgbToLinear[p[0]], G: srgbToLinear[p[1]], B: srgbToLinear[p[2]], A: float32(p[3]) * (1.0 / 255)}
}

func (s *sampler) sample(u, v float32) f32color.RGBA {
	if s.nearest {
		x := clampInt(int(math.Floor(float64(u*float32(s.w)))), 0, s.w-1)
		y := clampInt(int(math.Floor(float64(v*float32(s.h)))), 0, s.h-1)
		return texel(s.src, s.src.Rect.Min.X+x, s.src.Rect.Min.Y+y)
	}
	if s.lod <= 0 || len(s.mips) == 0 {
		return s.bilinear(nil, s.w, s.h, u, v)
	}
	l0 := int(s.lod)
	f := s.lod - float32(l0)
	a := s.level(l0, u, v)
	if f == 0 || l0+1 > len(s.mips) {
		return a
	}
	return lerpRGBA(a, s.level(l0+1, u, v), f)
}

func (s *sampler) level(l int, u, v float32) f32color.RGBA {
	if l == 0 {
		return s.bilinear(nil, s.w, s.h, u, v)
	}
	m := s.mips[min(l, len(s.mips))-1]
	return s.bilinear(m, m.w, m.h, u, v)
}

func (s *sampler) bilinear(m *mipLevel, w, h int, u, v float32) f32color.RGBA {
	fx := u*float32(w) - 0.5
	fy := v*float32(h) - 0.5
	x0 := int(math.Floor(float64(fx)))
	y0 := int(math.Floor(float64(fy)))
	tx := fx - float32(x0)
	ty := fy - float32(y0)
	at := func(x, y int) f32color.RGBA {
		x = clampInt(x, 0, w-1)
		y = clampInt(y, 0, h-1)
		if m != nil {
			return m.pix[y*w+x]
		}
		return texel(s.src, s.src.Rect.Min.X+x, s.src.Rect.Min.Y+y)
	}
	top := lerpRGBA(at(x0, y0), at(x0+1, y0), tx)
	bot := lerpRGBA(at(x0, y0+1), at(x0+1, y0+1), tx)
	return lerpRGBA(top, bot, ty)
}

func clampInt(v, lo, hi int) int {
	return min(max(v, lo), hi)
}

var (
	srgbToLinear [256]float32
	// linearToSRGB maps a linear value in [0, 1], in steps of 1/65535,
	// to its rounded sRGB byte.
	linearToSRGB [65536]uint8
)

func init() {
	for i := range srgbToLinear {
		c := float64(i) / 255
		if c <= 0.04045 {
			srgbToLinear[i] = float32(c / 12.92)
		} else {
			srgbToLinear[i] = float32(math.Pow((c+0.055)/1.055, 2.4))
		}
	}
	for i := range linearToSRGB {
		c := float64(i) / 65535
		var s float64
		if c <= 0.0031308 {
			s = c * 12.92
		} else {
			s = 1.055*math.Pow(c, 1/2.4) - 0.055
		}
		linearToSRGB[i] = uint8(math.Round(s * 255))
	}
}

// encodeSRGB returns the sRGB byte of a linear value. What isn't a
// number is 0.
func encodeSRGB(v float32) uint8 {
	if !(v > 0) {
		return 0
	}
	if v >= 1 {
		return 255
	}
	return linearToSRGB[int(v*65535+0.5)]
}

// encodeAlpha returns the byte of an alpha. What isn't a number is 0.
func encodeAlpha(v float32) uint8 {
	if !(v > 0) {
		return 0
	}
	if v >= 1 {
		return 255
	}
	return uint8(v*255 + 0.5)
}
