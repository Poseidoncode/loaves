// SPDX-License-Identifier: Unlicense OR MIT

//go:build !js

package opengl

import "github.com/Poseidoncode/loaves/internal/gl"

// glNames returns the OpenGL names of a framebuffer and a texture.
func glNames(fbo gl.Framebuffer, tex gl.Texture) (uint, uint) { return fbo.V, tex.V }
