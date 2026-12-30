// SPDX-License-Identifier: Unlicense OR MIT

package app

// uiaElementFromPointCallback is ElementProviderFromPoint(this, x, y,
// out): on amd64 the two doubles take the second and third argument
// slots.
func uiaElementFromPointCallback(this, x, y, out uintptr) uintptr {
	return uiaElementFromPoint(this, out)
}
