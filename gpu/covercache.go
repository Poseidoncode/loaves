// SPDX-License-Identifier: Unlicense OR MIT

package gpu

import (
	"image"
	"slices"

	"github.com/Poseidoncode/loaves/gpu/internal/driver"
	"github.com/Poseidoncode/loaves/internal/env"
	"github.com/Poseidoncode/loaves/internal/f32"
)

// cacheCovers keeps the coverage of small clip paths in an atlas from one
// frame to the next, so a path that comes back unchanged, or moved by
// whole pixels, is not stenciled again. Set LOAVES_NOCOVERCACHE=1 to
// stencil every path every frame, for comparison.
var cacheCovers = env.Get("NOCOVERCACHE") == ""

const (
	// coverCacheBase is added to the page index of placements in the
	// coverage cache, to tell them from placements in the per frame
	// atlases.
	coverCacheBase = 1 << 16
	// coverCacheMax is the largest width and height of a cached path.
	// Larger paths are rare, and would fill the atlas quickly.
	coverCacheMax = 256
	// coverIdleFrames is the number of frames an entry of the atlas is
	// kept without being drawn.
	coverIdleFrames = 120
	// coverCachePage is the width and height of the cache atlas.
	coverCachePage = 2048
	// coverLargeBase is added to coverCacheBase for the textures of
	// large paths, which don't share a page.
	coverLargeBase = 1 << 12
	// coverLargeBudget limits the pixels of all the textures of large
	// paths together: as much as a page of the atlas.
	coverLargeBudget = coverCachePage * coverCachePage
	// coverLargeStep rounds the size of a large path's texture up, so a
	// texture can serve a path whose size changed a little.
	coverLargeStep = 64
)

// coverCache is an atlas of path coverage that lasts between frames.
// Space is never reused while the atlas lives: when it is full, every
// entry is dropped and the atlas is cleared.
type coverCache struct {
	pages   []coverPage
	packer  packer
	entries map[coverKey]coverEntry
	// seen and lastSeen hold the paths drawn in this and the last frame
	// that are not cached yet. A path is cached the second frame in a
	// row it appears, so paths whose key changes every frame don't use
	// up the atlas.
	seen, lastSeen map[coverKey]struct{}
	// frame counts frames, and lastReset is the frame of the last reset.
	frame, lastReset int
	// pausedUntil stops new entries until that frame. When the paths of
	// a frame keep overflowing the atlas, caching only costs extra
	// clears.
	pausedUntil int
	// large holds a texture for each large path in the cache, paths
	// wider or taller than coverCacheMax, such as the outline of a
	// card. Such paths would fill the atlas, and drawing them into a
	// stencil in every frame costs more than the space.
	large []largeCover
}

// largeCover is the texture of one large path, or an empty slot when
// fbo.tex is nil.
type largeCover struct {
	fbo FBO
	// inUse is set while an entry has its coverage in fbo.
	inUse bool
	// idle counts the frames since the texture was last used.
	idle int
}

type coverEntry struct {
	place placement
	// used is set when the entry was drawn in the current frame.
	used bool
	// idle counts the frames since the entry was last drawn.
	idle int
	// fresh is set in the frame the entry was placed, until its path is
	// stenciled: a second look at the entry in that frame must stencil
	// it too.
	fresh bool
}

type coverPage struct {
	fbo FBO
	// clear is set while the page must be cleared before use.
	clear bool
}

// coverKey identifies the coverage of a path: the path and its transform,
// its offset relative to its clip area and the size of the clip area.
type coverKey struct {
	// path is the hash of the path's vertices, so that the same path
	// recorded anew in a later frame finds its coverage.
	path uint64
	off  f32.Point
	size image.Point
}

// Path cache states.
const (
	coverNone = iota
	// coverHit marks a path whose coverage is already in the cache.
	coverHit
	// coverNew marks a path placed in the cache this frame, which must
	// be stenciled there.
	coverNew
)

func pathCoverKey(p *pathOp) coverKey {
	return coverKey{
		path: p.content,
		off:  p.off.Sub(f32.Pt(float32(p.clip.Min.X), float32(p.clip.Min.Y))),
		size: p.clip.Size(),
	}
}

func (c *coverCache) fbo(idx int) FBO {
	if i := idx - coverCacheBase - coverLargeBase; i >= 0 {
		return c.large[i].fbo
	}
	return c.pages[idx-coverCacheBase].fbo
}

// isLarge reports whether a placement is in a large path's texture.
func isLarge(p placement) bool {
	return p.Idx >= coverCacheBase+coverLargeBase
}

// addLarge finds or makes a texture for a large path of size s. It
// returns false when the textures would use more than
// coverLargeBudget pixels.
func (c *coverCache) addLarge(ctx driver.Device, s image.Point) (placement, bool) {
	maxSize := ctx.Caps().MaxTextureSize
	if s.X > maxSize || s.Y > maxSize {
		return placement{}, false
	}
	// The smallest free texture that holds s.
	best := -1
	for i, l := range c.large {
		if l.fbo.tex == nil || l.inUse || l.fbo.size.X < s.X || l.fbo.size.Y < s.Y {
			continue
		}
		if best == -1 || area(l.fbo.size) < area(c.large[best].fbo.size) {
			best = i
		}
	}
	if best == -1 {
		d := image.Pt(roundUp(s.X, coverLargeStep), roundUp(s.Y, coverLargeStep))
		d = image.Pt(min(d.X, maxSize), min(d.Y, maxSize))
		used := 0
		for _, l := range c.large {
			used += area(l.fbo.size)
		}
		// Make room by dropping free textures, the longest unused first.
		for used+area(d) > coverLargeBudget {
			drop := -1
			for i, l := range c.large {
				if l.fbo.tex != nil && !l.inUse && (drop == -1 || l.idle > c.large[drop].idle) {
					drop = i
				}
			}
			if drop == -1 {
				return placement{}, false
			}
			used -= area(c.large[drop].fbo.size)
			c.dropLarge(drop)
		}
		tex, err := ctx.NewTexture(driver.TextureFormatFloat, d.X, d.Y, driver.FilterNearest, driver.FilterNearest,
			driver.BufferBindingTexture|driver.BufferBindingFramebuffer)
		if err != nil {
			return placement{}, false
		}
		best = slices.IndexFunc(c.large, func(l largeCover) bool { return l.fbo.tex == nil })
		if best == -1 {
			best = len(c.large)
			c.large = append(c.large, largeCover{})
		}
		c.large[best] = largeCover{fbo: FBO{size: d, tex: tex}}
	}
	c.large[best].inUse = true
	c.large[best].idle = 0
	return placement{Idx: coverCacheBase + coverLargeBase + best}, true
}

// dropLarge releases the texture at index i and leaves its slot empty,
// so the indices of other textures don't change.
func (c *coverCache) dropLarge(i int) {
	c.large[i].fbo.tex.Release()
	c.large[i] = largeCover{}
}

// freeLarge marks the texture of a dropped entry free for another path.
func (c *coverCache) freeLarge(p placement) {
	if isLarge(p) {
		c.large[p.Idx-coverCacheBase-coverLargeBase].inUse = false
	}
}

func area(s image.Point) int { return s.X * s.Y }

func roundUp(v, step int) int { return (v + step - 1) / step * step }

// reset drops every entry and schedules the pages for clearing.
func (c *coverCache) reset() {
	if c.lastReset > 0 && c.frame-c.lastReset <= 2 {
		// The atlas overflowed in frames close together: the frames
		// use more paths than it holds.
		c.pausedUntil = c.frame + 120
	}
	c.lastReset = c.frame
	for k, e := range c.entries {
		if isLarge(e.place) {
			// Large paths have textures of their own and stay.
			continue
		}
		delete(c.entries, k)
	}
	c.packer.clear()
	for i := range c.pages {
		c.pages[i].clear = true
	}
}

// add allocates space for a path of size s, adding a page if there is
// room for none.
func (c *coverCache) add(ctx driver.Device, s image.Point) (placement, bool) {
	if c.packer.maxDims == (image.Point{}) {
		d := min(coverCachePage, ctx.Caps().MaxTextureSize)
		c.packer.maxDims = image.Pt(d, d)
	}
	if p, ok := c.packer.tryAdd(s); ok {
		p.Idx += coverCacheBase
		return p, true
	}
	// One page is enough for the paths of a typical frame.
	if len(c.packer.sizes) > 0 {
		return placement{}, false
	}
	c.packer.newPage()
	if len(c.pages) == 0 {
		d := c.packer.maxDims
		tex, err := ctx.NewTexture(driver.TextureFormatFloat, d.X, d.Y, driver.FilterNearest, driver.FilterNearest,
			driver.BufferBindingTexture|driver.BufferBindingFramebuffer)
		if err != nil {
			panic(err)
		}
		c.pages = append(c.pages, coverPage{fbo: FBO{size: d, tex: tex}, clear: true})
	}
	p, ok := c.packer.tryAdd(s)
	p.Idx += coverCacheBase
	return p, ok
}

func (c *coverCache) release() {
	for _, p := range c.pages {
		p.fbo.tex.Release()
	}
	c.pages = nil
	for _, l := range c.large {
		if l.fbo.tex != nil {
			l.fbo.tex.Release()
		}
	}
	c.large = nil
	c.packer.clear()
	clear(c.entries)
}

// placeCovers looks up the paths of a frame in the coverage cache,
// and places paths that came back from the last frame in it. It marks
// each path with its cache state, and returns false for paths that must
// go in the per frame atlases.
func (r *renderer) placeCovers(ops []*pathOp) {
	c := &r.pather.stenciler.covers
	if c.entries == nil {
		c.entries = make(map[coverKey]coverEntry)
		c.seen = make(map[coverKey]struct{})
		c.lastSeen = make(map[coverKey]struct{})
	}
	c.seen, c.lastSeen = c.lastSeen, c.seen
	clear(c.seen)
	// Drop entries not drawn for a while. Keys hash the paths'
	// vertices, so an entry stays right for as long as it is kept, even
	// while frames drawn in part leave it out. Large entries hold a
	// texture each, and go after one idle frame as before.
	for k, e := range c.entries {
		if e.used {
			e.idle = 0
		} else {
			e.idle++
		}
		if e.idle > coverIdleFrames || (e.idle > 0 && isLarge(e.place)) {
			c.freeLarge(e.place)
			delete(c.entries, k)
			continue
		}
		e.used = false
		e.fresh = false
		c.entries[k] = e
	}
	for i := range c.large {
		c.large[i].idle++
	}
	// Release textures of large paths unused for a while.
	for i := range c.large {
		if c.large[i].fbo.tex != nil && !c.large[i].inUse && c.large[i].idle > 60 {
			c.dropLarge(i)
		}
	}
	c.frame++
	full := c.frame < c.pausedUntil
	for attempt := 0; attempt < 2; attempt++ {
		retry := false
		for _, p := range ops {
			p.cover = coverNone
			sz := p.clip.Size()
			if p.clip.Empty() {
				continue
			}
			large := sz.X > coverCacheMax || sz.Y > coverCacheMax
			if p.content == 0 {
				continue
			}
			k := pathCoverKey(p)
			if e, ok := c.entries[k]; ok {
				e.used = true
				c.entries[k] = e
				p.place = e.place
				p.cover = coverHit
				if e.fresh {
					p.cover = coverNew
				}
				if isLarge(e.place) {
					c.large[e.place.Idx-coverCacheBase-coverLargeBase].idle = 0
				}
				continue
			}
			if large {
				// A large path is cached the second frame in a row it
				// appears, in a texture of its own.
				if _, ok := c.lastSeen[k]; !ok {
					c.seen[k] = struct{}{}
					continue
				}
				place, ok := c.addLarge(r.ctx, sz)
				if !ok {
					c.seen[k] = struct{}{}
					continue
				}
				c.entries[k] = coverEntry{place: place, used: true, fresh: true}
				p.place = place
				p.cover = coverNew
				continue
			}
			if _, ok := c.lastSeen[k]; !ok || full {
				c.seen[k] = struct{}{}
				continue
			}
			place, ok := c.add(r.ctx, sz)
			if !ok {
				if attempt == 0 {
					// Start over with an empty atlas.
					c.reset()
					retry = true
					break
				}
				full = true
				c.seen[k] = struct{}{}
				continue
			}
			c.entries[k] = coverEntry{place: place, used: true}
			p.place = place
			p.cover = coverNew
		}
		if !retry {
			return
		}
	}
}

// stencilCovers stencils the paths placed in the coverage cache this
// frame.
func (r *renderer) stencilCovers(pathCache *opCache, ops []*pathOp) {
	c := &r.pather.stenciler.covers
	for i := range c.pages {
		pg := &c.pages[i]
		idx := coverCacheBase + i
		begun := false
		for _, p := range ops {
			if p.cover != coverNew || p.place.Idx != idx {
				continue
			}
			if !begun {
				begun = true
				d := driver.LoadDesc{Action: driver.LoadActionKeep}
				if pg.clear {
					d.Action = driver.LoadActionClear
					pg.clear = false
				}
				r.ctx.BeginRenderPass(pg.fbo.tex, d)
				r.ctx.BindPipeline(r.pather.stenciler.pipeline.pipeline.pipeline)
				r.ctx.BindIndexBuffer(r.pather.stenciler.indexBuf)
			}
			v, _ := pathCache.get(p.pathKey)
			r.pather.stencilPath(p.clip, p.off, p.place.Pos, v.data)
		}
		if begun {
			r.ctx.EndRenderPass()
		}
	}
	for i := range c.large {
		idx := coverCacheBase + coverLargeBase + i
		for _, p := range ops {
			if p.cover != coverNew || p.place.Idx != idx {
				continue
			}
			// The texture may hold an earlier path: clear it.
			r.ctx.BeginRenderPass(c.large[i].fbo.tex, driver.LoadDesc{Action: driver.LoadActionClear})
			r.ctx.BindPipeline(r.pather.stenciler.pipeline.pipeline.pipeline)
			r.ctx.BindIndexBuffer(r.pather.stenciler.indexBuf)
			v, _ := pathCache.get(p.pathKey)
			r.pather.stencilPath(p.clip, p.off, p.place.Pos, v.data)
			r.ctx.EndRenderPass()
			break
		}
	}
}
