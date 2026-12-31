// SPDX-License-Identifier: Unlicense OR MIT

package stroke

import (
	"encoding/binary"
	"math"
	"testing"

	"github.com/Poseidoncode/loaves/internal/f32"
	"github.com/Poseidoncode/loaves/internal/ops"
	"github.com/Poseidoncode/loaves/internal/scene"
)

func TestJoinNeedsArc(t *testing.T) {
	for _, tc := range []struct {
		hw    float32
		angle float64 // degrees
		want  bool
	}{
		{1.5, 0, false},
		{1.5, 5, false},  // sagitta 0.0014
		{1.5, 13, false}, // 0.0096
		{1.5, 14, true},  // 0.0112
		{1.5, 90, true},
		{1.5, 180, true},
		{1.5, -10, false},
		{1.5, -90, true},
		{100, 2, true},      // 0.015: wide strokes keep their arcs
		{100, 1, false},     // 0.0038
		{0.004, 180, false}, // the whole stroke is thinner than the tolerance
		{0, 90, false},
	} {
		a := tc.angle * math.Pi / 180
		n0 := f32.Pt(tc.hw, 0)
		n1 := f32.Pt(tc.hw*float32(math.Cos(a)), tc.hw*float32(math.Sin(a)))
		if got := joinNeedsArc(tc.hw, n0, n1); got != tc.want {
			sag := float64(tc.hw) * (1 - math.Cos(a/2))
			t.Errorf("hw %v angle %v° (sagitta %.4f): got %v, want %v", tc.hw, tc.angle, sag, got, tc.want)
		}
	}
}

// TestStraightJoinsKeepOutline checks that a dense polyline, whose joins
// become straight, still strokes to a closed outline of the right width.
func TestStraightJoinsKeepOutline(t *testing.T) {
	var path []byte
	contour := uint32(1)
	prev := f32.Pt(0, 50)
	for i := 1; i <= 200; i++ {
		p := f32.Pt(float32(i), 50+10*float32(math.Sin(float64(i)/20)))
		path = appendLine(path, contour, prev, p)
		prev = p
	}
	var s Stroker
	quads := s.Stroke(StrokeStyle{Width: 3}, path)
	if len(quads) == 0 {
		t.Fatal("no outline")
	}
	for i := 1; i < len(quads); i++ {
		if quads[i].Contour == quads[i-1].Contour && quads[i].Quad.From != quads[i-1].Quad.To {
			t.Fatalf("quad %d starts at %v, the last ended at %v", i, quads[i].Quad.From, quads[i-1].Quad.To)
		}
	}
	// Every outline point lies hw from the polyline, within tolerance.
	for _, q := range quads {
		for _, p := range []f32.Point{q.Quad.From, q.Quad.To} {
			d := distToSine(p)
			if d > 1.5+0.05 {
				t.Fatalf("outline point %v is %v from the line, want at most 1.5", p, d)
			}
		}
	}
}

func distToSine(p f32.Point) float32 {
	best := float32(math.Inf(1))
	for i := 0; i <= 2000; i++ {
		x := float32(i) / 10
		y := 50 + 10*float32(math.Sin(float64(x)/20))
		if x < 1 {
			y = 50 + (10*float32(math.Sin(1.0/20)))*x // the first segment starts at (0, 50)
		}
		best = min(best, lenPt(p.Sub(f32.Pt(x, y))))
	}
	return best
}

func appendLine(path []byte, contour uint32, from, to f32.Point) []byte {
	var buf [scene.CommandSize + 4]byte
	binary.LittleEndian.PutUint32(buf[:], contour)
	ops.EncodeCommand(buf[4:], scene.Line(from, to))
	return append(path, buf[:]...)
}

// BenchmarkStrokePolyline strokes a line of 1000 points, like a chart's.
func BenchmarkStrokePolyline(b *testing.B) {
	var path []byte
	prev := f32.Pt(0, 50)
	for i := 1; i <= 1000; i++ {
		p := f32.Pt(float32(i), 50+20*float32(math.Sin(float64(i)/15))+float32(i%7))
		path = appendLine(path, 1, prev, p)
		prev = p
	}
	var s Stroker
	b.ReportAllocs()
	for b.Loop() {
		s.Stroke(StrokeStyle{Width: 3}, path)
	}
}
