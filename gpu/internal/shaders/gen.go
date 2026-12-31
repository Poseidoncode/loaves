// SPDX-License-Identifier: Unlicense OR MIT

// Package shaders holds the GPU programs of the renderer that are not
// in gioui.org/shader/gio, compiled for every GPU API.
//
// Regenerate with go generate; it needs glslangValidator, spirv-cross
// and, on macOS, the Xcode Metal toolchain. Without fxc.exe the
// Direct3D programs are left out, and the renderer does without them.
package shaders

//go:generate go run gioui.org/shader/cmd/convertshaders -package shaders -dir .
