// SPDX-License-Identifier: Unlicense OR MIT

package stroke

import (
	"encoding/binary"
	"math"
	"math/rand/v2"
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

// TestLineFastPath checks that straight segments offset without the
// curve flattening give the same outline as with it.
func TestLineFastPath(t *testing.T) {
	rng := rand.New(rand.NewPCG(1, 2))
	for c := range 200 {
		var path []byte
		contour := uint32(1)
		prev := f32.Pt(rng.Float32()*800, rng.Float32()*400)
		n := 2 + rng.IntN(300)
		for i := range n {
			var p f32.Point
			switch rng.IntN(10) {
			case 0: // a sharp turn
				p = prev.Add(f32.Pt(rng.Float32()*40-20, rng.Float32()*40-20))
			case 1: // a new contour
				contour++
				prev = f32.Pt(rng.Float32()*800, rng.Float32()*400)
				p = prev.Add(f32.Pt(1, 1))
			default: // a chart's next point
				p = prev.Add(f32.Pt(1+rng.Float32()*2, rng.Float32()*10-5))
			}
			if i == n-1 && c%5 == 0 {
				p = f32.Pt(0, 0) // sometimes close back on a distant point
			}
			path = appendLine(path, contour, prev, p)
			prev = p
		}
		if c%7 == 0 {
			// A curve among the lines.
			var buf [scene.CommandSize + 4]byte
			binary.LittleEndian.PutUint32(buf[:], contour)
			ops.EncodeCommand(buf[4:], scene.Quad(prev, prev.Add(f32.Pt(10, 30)), prev.Add(f32.Pt(20, 0))))
			path = append(path, buf[:]...)
		}
		for _, w := range []float32{1, 3, 12} {
			var fast, slow Stroker
			got := append(StrokeQuads(nil), fast.Stroke(StrokeStyle{Width: w}, path)...)
			lineFastPath = false
			want := slow.Stroke(StrokeStyle{Width: w}, path)
			lineFastPath = true
			if len(got) != len(want) {
				t.Fatalf("case %d width %v: %d quads, want %d", c, w, len(got), len(want))
			}
			for i := range got {
				if !sameBits(got[i], want[i]) {
					t.Fatalf("case %d width %v quad %d: %v, want %v", c, w, i, got[i], want[i])
				}
			}
		}
	}
}

func sameBits(a, b StrokeQuad) bool {
	pa := [3]f32.Point{a.Quad.From, a.Quad.Ctrl, a.Quad.To}
	pb := [3]f32.Point{b.Quad.From, b.Quad.Ctrl, b.Quad.To}
	for i := range pa {
		if math.Float32bits(pa[i].X) != math.Float32bits(pb[i].X) || math.Float32bits(pa[i].Y) != math.Float32bits(pb[i].Y) {
			return false
		}
	}
	return a.Contour == b.Contour
}

// TestArcSegments checks that an arc of a thin stroke, drawn with fewer
// segments than 16 per circle, stays within strokeTolerance of the
// circle, and that wide arcs keep 16 per circle.
func TestArcSegments(t *testing.T) {
	for _, r := range []float64{0, 0.5, 1.5, 6.4, 20, 100, 1000} {
		for _, deg := range []float64{1, 30, 90, 180, -180, 360} {
			angle := float32(deg * math.Pi / 180)
			n := arcSegments(r, angle)
			max16 := segmentsFor(angle, 2*math.Pi/16)
			if n > max16 || r >= 3 && n != max16 {
				t.Errorf("r %v angle %v°: %d segments, want at most %d, and %[4]d for r >= 3", r, deg, n, max16)
			}
			var qs StrokeQuads
			qs = append(qs, StrokeQuad{Quad: QuadSegment{To: f32.Pt(float32(r), 0)}})
			qs.arc(f32.Pt(-float32(r), 0), f32.Pt(-float32(r), 0), angle)
			if got := len(qs) - 1; got != n {
				t.Errorf("r %v angle %v°: arc drew %d segments, want %d", r, deg, got, n)
			}
			var worst float64
			for _, q := range qs[1:] {
				for i := 0; i <= 64; i++ {
					u := float32(i) / 64
					p := q.Quad.From.Mul((1 - u) * (1 - u)).Add(q.Quad.Ctrl.Mul(2 * (1 - u) * u)).Add(q.Quad.To.Mul(u * u))
					worst = max(worst, math.Abs(math.Hypot(float64(p.X), float64(p.Y))-r))
				}
			}
			// At 16 per circle, as before, a large circle strays further.
			if n < segmentsFor(angle, 2*math.Pi/16) && worst > strokeTolerance {
				t.Errorf("r %v angle %v°: %d segments stray %.4f from the circle", r, deg, n, worst)
			}
		}
	}
}
