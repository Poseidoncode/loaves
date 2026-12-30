// SPDX-License-Identifier: Unlicense OR MIT

package app

// uiaElementFromPointCallback is ElementProviderFromPoint(this, x, y,
// out): on arm64 the doubles go in floating-point registers.
func uiaElementFromPointCallback(this, out uintptr) uintptr {
	return uiaElementFromPoint(this, out)
}
