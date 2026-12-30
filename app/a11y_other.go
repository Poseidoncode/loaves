// SPDX-License-Identifier: Unlicense OR MIT

//go:build !(linux && !android) && !windows && !(darwin && !ios && gioa11ymac)

package app

// newA11yBridge returns nil: this platform has no desktop bridge
// (Android has its own in os_android.go).
func newA11yBridge(w *Window) a11yBridge { return nil }
