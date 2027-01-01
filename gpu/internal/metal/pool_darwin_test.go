// SPDX-License-Identifier: Unlicense OR MIT

package metal

import "testing"

func TestPoolClass(t *testing.T) {
	for _, tc := range []struct{ size, want int }{
		{1, poolMinClass},
		{poolMinClass, poolMinClass},
		{poolMinClass + 1, 10 << 10},
		{1 << 20, 1 << 20},
		{1<<20 + 1, 1<<20 + 1<<18},
		{3_400_000, 3_670_016}, // 3.5 MiB
	} {
		got := poolClass(tc.size)
		if got != tc.want {
			t.Errorf("poolClass(%d) = %d, want %d", tc.size, got, tc.want)
		}
		if got < tc.size || (tc.size > poolMinClass && got > tc.size+tc.size/4) {
			t.Errorf("poolClass(%d) = %d wastes too much", tc.size, got)
		}
	}
	// Sizes that differ a little share a class.
	if poolClass(3_300_000) != poolClass(3_400_000) {
		t.Error("near sizes in different classes")
	}
}

// TestPoolBudgetGrows checks that a frame that releases more than the
// base budget keeps all its buffers for the next frame, where a fixed
// budget dropped the last of them in every frame.
func TestPoolBudgetGrows(t *testing.T) {
	const class = 1536 << 10
	var p bufferPool
	// A first frame that fits the base budget: 5 buffers, 7.5 MiB.
	p.frame()
	for i := 0; i < 5; i++ {
		p.put(class, 1)
	}
	// The next frame reuses them and releases two more than the base
	// budget holds. A dropped buffer would reach CFRelease with a made-up
	// handle, so the test would crash.
	p.frame()
	for i := 0; i < 5; i++ {
		if p.get(class) == 0 {
			t.Fatalf("buffer %d of the first frame was not reused", i)
		}
	}
	for i := 0; i < 7; i++ {
		p.put(class, 1)
	}
	if p.size != 7*class {
		t.Errorf("pool keeps %d bytes, want %d", p.size, 7*class)
	}
	if p.size <= poolBudget {
		t.Errorf("test does not go over the base budget of %d", poolBudget)
	}
}
