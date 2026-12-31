// SPDX-License-Identifier: Unlicense OR MIT

package gpu

import (
	"encoding/binary"
	"testing"

	"github.com/Poseidoncode/loaves/internal/f32"
	"github.com/Poseidoncode/loaves/internal/ops"
	"github.com/Poseidoncode/loaves/internal/scene"
)

func memoPath(y float32) []byte {
	var path []byte
	prev := f32.Pt(0, y)
	for _, p := range []f32.Point{f32.Pt(10, y+5), f32.Pt(20, y), f32.Pt(30, y+5)} {
		var buf [scene.CommandSize + 4]byte
		binary.LittleEndian.PutUint32(buf[:], 1)
		ops.EncodeCommand(buf[4:], scene.Line(prev, p))
		path = append(path, buf[:]...)
		prev = p
	}
	return path
}

func TestVertMemoKeepsSecondBuild(t *testing.T) {
	var d drawOps
	path := memoPath(10)
	frame := func() { d.vertCache = d.vertCache[:0]; d.vertMemo.nextFrame() }

	frame()
	v1, _, h1, kept := d.buildVertsMemo(path, f32.AffineId(), false, 2)
	if kept {
		t.Fatal("first build kept, want it only remembered")
	}
	if len(d.vertMemo.entries) != 0 || d.vertMemo.size != 0 {
		t.Fatalf("memo holds %d entries, %d bytes after one build", len(d.vertMemo.entries), d.vertMemo.size)
	}
	want := append([]byte(nil), v1...)

	frame()
	v2, _, h2, kept := d.buildVertsMemo(path, f32.AffineId(), false, 2)
	if !kept || h2 != h1 || string(v2) != string(want) {
		t.Fatalf("second build: kept %v, same hash %v, same vertices %v", kept, h2 == h1, string(v2) == string(want))
	}

	frame()
	n := len(d.vertCache)
	v3, _, _, kept := d.buildVertsMemo(path, f32.AffineId(), false, 2)
	if !kept || &v3[0] != &v2[0] || len(d.vertCache) != n {
		t.Fatal("third build did not reuse the kept vertices")
	}
}

func TestVertMemoSkipsChangingPaths(t *testing.T) {
	var d drawOps
	for i := range 500 {
		d.vertCache = d.vertCache[:0]
		d.vertMemo.nextFrame()
		if _, _, _, kept := d.buildVertsMemo(memoPath(float32(i)), f32.AffineId(), false, 2); kept {
			t.Fatalf("frame %d: a path never built before was kept", i)
		}
	}
	if len(d.vertMemo.entries) != 0 || d.vertMemo.size != 0 {
		t.Fatalf("memo holds %d entries, %d bytes of paths used once", len(d.vertMemo.entries), d.vertMemo.size)
	}
	if len(d.vertMemo.seen) > vertMemoIdle+60 {
		t.Fatalf("memo remembers %d paths, want those of the last %d frames", len(d.vertMemo.seen), vertMemoIdle)
	}
}
