// SPDX-License-Identifier: Unlicense OR MIT

package app

// uiaElementFromPointCallback is ElementProviderFromPoint(this, x, y,
// out): on 386 each double takes two stack words, which stdcall must pop.
func uiaElementFromPointCallback(this, x0, x1, y0, y1, out uintptr) uintptr {
	return uiaElementFromPoint(this, out)
}
