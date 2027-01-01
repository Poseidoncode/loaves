// SPDX-License-Identifier: Unlicense OR MIT

package metal

/*
#include <CoreFoundation/CoreFoundation.h>
*/
import "C"

import "math/bits"

const (
	// poolMinClass is the smallest buffer the pool keeps: smaller
	// buffers live in client memory, see NewBuffer.
	poolMinClass = 8 << 10
	// poolBudget bounds the bytes of the buffers waiting in the pool, when
	// frames release few. A frame that releases more, such as one of
	// large transformed paths, raises the bound to twice what it
	// released, up to poolBudgetMax: with a fixed bound the largest
	// buffers never fit, and were created anew in every frame.
	poolBudget    = 8 << 20
	poolBudgetMax = 64 << 20
	// poolIdleFrames is the number of frames a buffer waits in the pool
	// before it is released.
	poolIdleFrames = 60
)

// bufferPool keeps released GPU buffers to reuse them. A buffer
// released in a frame may still be read by the GPU, so it waits in
// pending until the next frame begins, when the GPU is done with the
// last frame's work.
type bufferPool struct {
	pending []pooledBuffer
	free    map[int][]pooledBuffer
	size    int // the bytes in pending and free
	frameNo int
	// released is the bytes released in this frame, kept or not, and
	// budget the bound on size for this frame, from the last frame's.
	released int
	budget   int
}

type pooledBuffer struct {
	buf   C.CFTypeRef
	class int
	frame int
}

// poolClass rounds size up to a step a quarter of a power of two, so
// that a buffer can be reused for paths whose size changes a little,
// and wastes at most a fifth of its memory.
func poolClass(size int) int {
	if size <= poolMinClass {
		return poolMinClass
	}
	step := 1 << (bits.Len(uint(size-1)) - 3)
	return (size + step - 1) &^ (step - 1)
}

func (p *bufferPool) get(class int) C.CFTypeRef {
	l := p.free[class]
	if len(l) == 0 {
		return 0
	}
	b := l[len(l)-1]
	p.free[class] = l[:len(l)-1]
	p.size -= class
	return b.buf
}

func (p *bufferPool) put(class int, buf C.CFTypeRef) {
	p.released += class
	if p.size+class > max(p.budget, poolBudget) {
		C.CFRelease(buf)
		return
	}
	p.size += class
	p.pending = append(p.pending, pooledBuffer{buf: buf, class: class, frame: p.frameNo})
}

// frame makes the buffers released in the last frame available, and
// releases those unused for poolIdleFrames frames. Call it once the GPU
// has finished the work submitted so far.
func (p *bufferPool) frame() {
	p.frameNo++
	p.budget = min(2*p.released, poolBudgetMax)
	p.released = 0
	if p.free == nil {
		p.free = make(map[int][]pooledBuffer)
	}
	for _, b := range p.pending {
		p.free[b.class] = append(p.free[b.class], b)
	}
	clear(p.pending)
	p.pending = p.pending[:0]
	if p.frameNo%poolIdleFrames != 0 {
		return
	}
	for class, l := range p.free {
		n := 0
		for _, b := range l {
			if p.frameNo-b.frame > poolIdleFrames {
				C.CFRelease(b.buf)
				p.size -= class
				continue
			}
			l[n] = b
			n++
		}
		clear(l[n:])
		p.free[class] = l[:n]
	}
}

func (p *bufferPool) release() {
	for _, b := range p.pending {
		C.CFRelease(b.buf)
	}
	for _, l := range p.free {
		for _, b := range l {
			C.CFRelease(b.buf)
		}
	}
	*p = bufferPool{}
}
