// SPDX-License-Identifier: Unlicense OR MIT

// Package shaders holds the GPU programs of the renderer that are not
// in gioui.org/shader/gio, compiled for every GPU API.
//
// Regenerate with go generate; it needs glslangValidator, spirv-cross,
// the Xcode Metal toolchain on macOS, and fxc.exe of the Windows SDK,
// through Wine on other systems. Without fxc.exe the Direct3D programs
// are left out, and the renderer draws strokes from their outlines.
package shaders

//go:generate go run gioui.org/shader/cmd/convertshaders -package shaders -dir .
