// SPDX-License-Identifier: Unlicense OR MIT

package gpu

import (
	"math"

	"github.com/Poseidoncode/loaves/internal/env"
	"github.com/Poseidoncode/loaves/internal/f32"
)

// memoVerts keeps the vertices built from a path's commands between
// frames, keyed by the commands' content, so that a path recorded anew
// in every frame, such as the outline of a text field, isn't stroked or
// split again. Set LOAVES_NOVERTMEMO=1 to build every path every frame.
var memoVerts = env.Get("NOVERTMEMO") == ""

const (
	// vertMemoIdle is the number of frames an entry is kept unused.
	vertMemoIdle = 120
	// vertMemoMax bounds the number of entries.
	vertMemoMax = 8192
	// vertMemoBytes bounds the vertices kept. Text that changes every
	// frame, such as a clock, would otherwise keep a path of every
	// value it showed for vertMemoIdle frames.
	vertMemoBytes = 2 << 20
)

type vertMemo struct {
	frame   int
	entries map[vertKey]*vertEntry
	// seen holds the frame in which paths not kept yet were last
	// built. A path is kept the second time it is built, so that paths
	// that change in every frame, such as a live chart's line, are not
	// copied into the memo only to be dropped unused.
	seen map[vertKey]int
	// size is the number of vertex bytes kept.
	size int
}

// vertKey holds no floats and has no padding, for the reason opKey
// doesn't: Go hashes and compares it as one block of memory. tr and
// strokeWidth are the bits of float32s.
type vertKey struct {
	commands    uint64
	n           int
	tr          [6]uint32
	strokeWidth uint32
	// outline is 1 for an outline and 0 for a fill, and not a bool, so
	// that the key has no padding.
	outline uint32
}

func newVertKey(pathData []byte, tr f32.Affine2D, outline bool, strokeWidth float32) vertKey {
	k := vertKey{commands: hashBytes(pathData), n: len(pathData), strokeWidth: math.Float32bits(strokeWidth)}
	sx, hx, ox, hy, sy, oy := tr.Elems()
	k.tr = [6]uint32{math.Float32bits(sx), math.Float32bits(hx), math.Float32bits(ox),
		math.Float32bits(hy), math.Float32bits(sy), math.Float32bits(oy)}
	if outline {
		k.outline = 1
	}
	return k
}

// hash returns the print of the vertices built for k. The same key
// always builds the same vertices, and the commands are far shorter
// than the vertices they make, so it is cheaper than hashing those.
func (k vertKey) hash() uint64 {
	h := mix(k.commands, uint64(k.n))
	for _, v := range k.tr {
		h = mix(h, uint64(v))
	}
	h = mix(h, uint64(k.strokeWidth))
	if k.outline != 0 {
		h = mix(h, 1)
	}
	return h
}

type vertEntry struct {
	verts  []byte
	bounds f32.Rectangle
	hash   uint64
	frame  int
}

// buildVertsMemo is buildVerts that reuses the vertices of the same
// commands built in an earlier frame. It also returns a print of the
// vertices, made from what built them, and whether they are kept past
// this frame.
func (d *drawOps) buildVertsMemo(pathData []byte, tr f32.Affine2D, outline bool, strWidth float32) ([]byte, f32.Rectangle, uint64, bool) {
	k := newVertKey(pathData, tr, outline, strWidth)
	if !memoVerts {
		verts, bounds := d.buildVerts(pathData, tr, outline, strWidth)
		return verts, bounds, k.hash(), false
	}
	m := &d.vertMemo
	if e, ok := m.entries[k]; ok {
		e.frame = m.frame
		return e.verts, e.bounds, e.hash, true
	}
	verts, bounds := d.buildVerts(pathData, tr, outline, strWidth)
	if isCapsules(verts) {
		// Capsules are encoded, not built: copying them into the memo
		// costs as much as encoding them again.
		return verts, bounds, k.hash(), false
	}
	if m.entries == nil {
		m.entries = make(map[vertKey]*vertEntry)
		m.seen = make(map[vertKey]int)
	}
	f, ok := m.seen[k]
	if ok && f == m.frame {
		// Built again in the same frame, as a partial frame does: not
		// a sign that the path lasts.
		return verts, bounds, k.hash(), false
	}
	if !ok || m.frame-f > vertMemoIdle {
		if len(m.seen) >= vertMemoMax {
			clear(m.seen)
		}
		m.seen[k] = m.frame
		return verts, bounds, k.hash(), false
	}
	delete(m.seen, k)
	if len(m.entries) >= vertMemoMax || m.size+len(verts) > vertMemoBytes {
		// Make room: first what wasn't used for a while, then what
		// wasn't used in this frame or the one before.
		for _, idle := range []int{vertMemoIdle, 1} {
			for k, e := range m.entries {
				if m.frame-e.frame > idle {
					m.size -= len(e.verts)
					delete(m.entries, k)
				}
			}
			if len(m.entries) < vertMemoMax && m.size+len(verts) <= vertMemoBytes {
				break
			}
		}
		if len(m.entries) >= vertMemoMax || m.size+len(verts) > vertMemoBytes {
			// What this frame uses fills the memo: build the path
			// anew next time.
			return verts, bounds, k.hash(), false
		}
	}
	e := &vertEntry{
		// The vertices of a frame live in a buffer reused by the next.
		verts:  append([]byte(nil), verts...),
		bounds: bounds,
		hash:   k.hash(),
		frame:  m.frame,
	}
	m.entries[k] = e
	m.size += len(e.verts)
	return e.verts, e.bounds, e.hash, true
}

// nextFrame starts a frame, and every 60 frames drops what wasn't used
// for vertMemoIdle frames.
func (m *vertMemo) nextFrame() {
	m.frame++
	if m.frame%60 != 0 {
		return
	}
	for k, e := range m.entries {
		if m.frame-e.frame > vertMemoIdle {
			m.size -= len(e.verts)
			delete(m.entries, k)
		}
	}
	for k, f := range m.seen {
		if m.frame-f > vertMemoIdle {
			delete(m.seen, k)
		}
	}
}
