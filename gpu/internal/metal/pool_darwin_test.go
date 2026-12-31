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
