// SPDX-License-Identifier: Unlicense OR MIT

package app

import (
	"runtime/debug"
	"runtime/metrics"
	"sync"
	"time"

	"github.com/Poseidoncode/loaves/internal/env"
)

// trimMemory is called after each frame. Once no frame has been drawn
// for trimAfter, it gives the heap's free memory back to the system,
// if more than trimFree is free, so that a program that drew a lot for
// a while, such as while scrolling, then rests holds about what it
// uses rather than its peak. A program that keeps drawing never pays
// for it, and one that rests pays once. Set LOAVES_NOTRIM=1 to leave
// this to Go's runtime.
func trimMemory() {
	if trimOff {
		return
	}
	trim.mu.Lock()
	defer trim.mu.Unlock()
	if trim.timer == nil {
		trim.timer = time.AfterFunc(trimAfter, trimNow)
		return
	}
	trim.timer.Reset(trimAfter)
}

func trimNow() {
	trim.mu.Lock()
	metrics.Read(trim.sample[:])
	trim.mu.Unlock()
	if v := trim.sample[0].Value; v.Kind() == metrics.KindUint64 && v.Uint64() >= trimFree {
		debug.FreeOSMemory()
	}
}

const (
	trimAfter = 3 * time.Second
	trimFree  = 4 << 20
)

var trimOff = env.Get("NOTRIM") != ""

var trim = struct {
	mu     sync.Mutex
	timer  *time.Timer
	sample [1]metrics.Sample
}{
	sample: [1]metrics.Sample{{Name: "/memory/classes/heap/free:bytes"}},
}
