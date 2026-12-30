// SPDX-License-Identifier: Unlicense OR MIT

package opengl

import "github.com/Poseidoncode/loaves/internal/gl"

// glNames returns zero in WebGL, where framebuffers and textures are
// JavaScript objects; the framebuffer is bound, which is what drawing
// needs.
func glNames(fbo gl.Framebuffer, tex gl.Texture) (uint, uint) { return 0, 0 }
