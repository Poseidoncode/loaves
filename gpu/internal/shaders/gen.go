// SPDX-License-Identifier: Unlicense OR MIT

// Package shaders holds the GPU programs of the renderer that are not
// in gioui.org/shader/gio, or differ from those, compiled for every GPU
// API.
//
// Regenerate with go generate; it needs glslangValidator, spirv-cross,
// the Xcode Metal toolchain on macOS, and fxc.exe of the Windows SDK,
// through Wine on other systems. Without fxc.exe the Direct3D programs
// are left out, which must not be committed: stencil.vert draws every
// path, so nothing would be drawn on Windows.
package shaders

//go:generate go run gioui.org/shader/cmd/convertshaders -package shaders -dir .
