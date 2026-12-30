// SPDX-License-Identifier: Unlicense OR MIT

package gpu

import (
	"hash/maphash"
	"reflect"
	"sync/atomic"

	"github.com/Poseidoncode/loaves/internal/customimg"
	"github.com/Poseidoncode/loaves/internal/dynimage"
	"github.com/Poseidoncode/loaves/internal/env"
	"github.com/Poseidoncode/loaves/internal/ops"
	"github.com/Poseidoncode/loaves/op"
)

// skipSameFrames lets the CPU renderer skip a frame whose ops read the
// same as the last one's, as when the pointer moves over a window
// without changing what it shows: the window's image already shows it.
// Set LOAVES_NOSAMEFRAME=1 to draw every frame.
var skipSameFrames = env.Get("NOSAMEFRAME") == ""

// skippedFrames counts the frames skipped, for tests.
var skippedFrames atomic.Int64

// framePrint tells whether a frame's ops are the same as the last
// frame's. It compares a hash of the ops' bytes and their references
// one by one, which costs a small part of collecting the ops; while
// frames keep changing, as during an animation, it looks at fewer of
// them.
type framePrint struct {
	// misses counts the frames in a row found to change, and skip the
	// frames left before looking again.
	misses, skip int
	reader       ops.Reader
	seed         maphash.Seed
	h            maphash.Hash
	sum          uint64
	refs         []any
	cur          []any
	valid        bool
}

// same reports whether root reads the same as in the last call. It
// reports false without looking for a while after frames kept
// changing.
func (f *framePrint) same(root *op.Ops) bool {
	if root == nil {
		f.valid = false
		return false
	}
	if f.skip > 0 {
		f.skip--
		if f.valid {
			// The next look has no frame to compare with.
			f.reset()
		}
		return false
	}
	if !f.valid {
		f.seed = maphash.MakeSeed()
	}
	f.h.SetSeed(f.seed)
	f.cur = f.cur[:0]
	comparable := true
	f.reader.Reset(&root.Internal)
	for e, ok := f.reader.Decode(); ok; e, ok = f.reader.Decode() {
		f.h.Write(e.Data)
		for _, r := range e.Refs {
			switch r.(type) {
			case *dynimage.Image, *customimg.Image:
				// Their pixels change under the same reference.
				comparable = false
			default:
				if r != nil && !reflect.TypeOf(r).Comparable() {
					comparable = false
				}
			}
			f.cur = append(f.cur, r)
		}
	}
	sum := f.h.Sum64()
	same := f.valid && comparable && sum == f.sum && len(f.cur) == len(f.refs)
	if same {
		for i, r := range f.cur {
			if r != f.refs[i] {
				same = false
				break
			}
		}
	}
	if same {
		f.misses = 0
	} else if f.valid {
		f.misses++
		if f.misses >= framePrintMisses {
			// Look at two frames in a row out of every few.
			f.skip = framePrintSkip
		}
	}
	f.sum = sum
	f.refs, f.cur = f.cur, f.refs
	// Don't keep what the last frame referred to alive longer.
	clear(f.cur)
	f.valid = comparable
	return same
}

const (
	// framePrintMisses is the number of changed frames in a row after
	// which framePrint looks at fewer frames, and framePrintSkip the
	// frames it then skips between looks.
	framePrintMisses = 4
	framePrintSkip   = 14
)

// reset forgets the last frame.
func (f *framePrint) reset() {
	f.valid = false
	clear(f.refs)
	f.refs = f.refs[:0]
}
