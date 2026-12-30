// SPDX-License-Identifier: Unlicense OR MIT

package gpu

import "image"

// SetPartialHook sets a function that gets the region drawn in each
// frame drawn in part.
func SetPartialHook(f func(region image.Rectangle)) { partialHook = f }

// SkippedFrames returns the number of frames the CPU renderer skipped
// for being the same as the last.
func SkippedFrames() int { return int(skippedFrames.Load()) }
