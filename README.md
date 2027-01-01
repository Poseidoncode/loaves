# Loaves

Loaves is a fork of [Gio](https://gioui.org), immediate mode GUI programs
in Go for Android, iOS, macOS, Linux, FreeBSD, OpenBSD, Windows and
WebAssembly. It began as Gio v0.10.3 with the changes made while building
the Fish widget library, and is maintained on its own from there.

    go get github.com/Poseidoncode/loaves

Its packages have Gio's names under a new module path:
`github.com/Poseidoncode/loaves/app` in place of `gioui.org/app`, and so
on. A program moves to Loaves by replacing `gioui.org` with
`github.com/Poseidoncode/loaves` in its imports; nothing else in Gio's API
changed, apart from the few points under "Differences from Gio's API".

A program should use Loaves or Gio, not both: their types are different
types, so a package written for Gio can't pass its ops or widgets to
Loaves.

## What comes with it

- **`x/explorer`, `x/markdown`, `x/richtext`, `x/styledtext`**: the
  packages of gioui.org/x v0.10.3 that Fish uses, moved to Loaves.
- **Fonts** load with github.com/Poseidoncode/typesetting, a fork of
  go-text/typesetting that keeps a font's tables without copying them.
- **gioui.org/shader**, Gio's compiled shaders, is still used as it is: it
  doesn't depend on Gio.

## Environment variables

The variables that tune drawing and platform code are named `LOAVES_...`,
such as `LOAVES_CPU=1` to draw with the CPU and `LOAVES_NOPARTIAL=1` to
redraw whole frames. Each still reads its Gio name, `GIO_...`, when the
Loaves name isn't set.

## Not yet moved

- **Packaging for Android and iOS.** Gio's `gogio` tool (gioui.org/cmd)
  sets `gioui.org/app.ID` and looks for imports of
  `gioui.org/app/permission`, which Loaves doesn't have. Until it is
  forked too, pass `-ldflags="-X github.com/Poseidoncode/loaves/app.ID=..."`
  and the permissions by hand.
- The Java, Objective-C and C names inside the platform code, such as
  `org.gioui.GioActivity` and `GioView`, keep Gio's names, since `gogio`
  and the Android and iOS project templates refer to them.

## Changes from Gio

On top of the unmodified Gio v0.10.3 source.

Speed:

- **Editor and Selectable** (`widget`, `text`): only the paragraphs that
  changed are laid out again. On an Apple M1, a key press in a text of
  2000 lines went from 6.3 ms to 0.07 ms, and of 20000 lines from 62 ms
  to 0.2 ms, with the layout already cached.
- **Hit testing and op handling** (`io/input`, `internal/ops`, `op`): clip
  areas are created only when something inside needs input.
- **Drawing** (`gpu`): draws that share state go out together, unchanged
  shapes are not stenciled again every frame, small images share a texture
  atlas, and nested opacity layers share textures. The first three cut the
  draw calls of the Fish gallery by 44% to 60%. `LOAVES_NOBATCH=1`,
  `LOAVES_NOCOVERCACHE=1` and `LOAVES_NOIMAGEATLAS=1` turn them off for
  comparison.

Platforms:

- **X11 without cgo** (`app`, `internal/egl`, `internal/gl`):
  `CGO_ENABLED=0` builds on Linux X11.
- IBus and Fcitx5 input, keyboard layouts with AltGr and dead keys, large
  clipboard transfers, and fixes for closing and resizing X11 windows.
- **Clipboard and file drags** (`app`): on X11 with cgo, Wayland and the
  web the clipboard carries HTML, pictures and other types besides text.
  On X11 with cgo and on Wayland, files drag out of windows
  (`Window.DragFiles`) and into them.
- **Pens** (`io/pointer`, `app`, branch `pen-input`): a new source,
  `pointer.Pen`, and `Event.Pressure`, `Tilt`, `Twist` and `Eraser`. On
  Windows, from `GetPointerPenInfo`, with the readings that arrive
  between messages (`GetPointerPenInfoHistory`) and positions with
  fractions of a pixel from the pen's himetric location. On Android,
  from the stylus and eraser tools' pressure, tilt and orientation, and
  pens hovering. Pens hover like a mouse: they get Move, Enter and Leave
  without touching, and drag to select text. Branch `pen-more` adds the
  rest: on Wayland, the tablet protocol (`zwp_tablet_v2`) with pressure,
  tilt, rotation, the eraser tool and the barrel button; on X11, the input
  extension (XInput 2.2, so programs now link libXi) reading pressure and
  tilt from pen devices' valuators, with positions in fractions of a
  pixel; on macOS, the pressure, tilt and rotation of tablet mouse events
  and the eraser end from proximity events; on iOS, Apple Pencil force,
  altitude and azimuth.
- **Dynamic images** (`op/paint`, `gpu`, branch `dynamic-image`):
  `paint.DynamicImage`, an image whose pixels change in place. Its texture
  stays and each frame uploads only the part edited since the last one,
  where a new `ImageOp` makes a new texture and uploads the whole image.
  Fish's canvas uses it for its tiles.
- **Custom images** (`op/paint`, `gpu`, branch `custom-image`):
  `paint.CustomImage`, an image the program draws itself with the GPU API
  in use, for shaders of its own such as live filters. Gio calls its draw
  function during rendering, when first drawn and after `Invalidate`,
  with the texture as that API sees it (`paint.CustomTarget`): an OpenGL
  framebuffer with the context current, a Direct3D 11 render target view,
  a Metal texture and command buffer, or a Vulkan image and command
  buffer. Gio puts its own state back afterwards.

Fixes:

- Crashes and hangs in `gpu` on invalid transforms, NaN opacity and large
  images.
- Pointer leaks, lost Enter and Leave events, a drag and drop crash and
  wrong bounds of rotated areas in `io/input`.
- Word deletion, redo and word movement in `Editor`. Masked text is no
  longer copied to the clipboard.
- A window destroyed with events still pending no longer hangs or opens a
  second window.
- Panics on very large text and damaged bitmap glyphs.
- `golang.org/x/image` v0.43.0, for four vulnerabilities in the TIFF
  decoder.

## Differences from Gio's API

`text.Glyph.Runes` is a `uint32`, not a `uint16`. Code that converts it or
stores it in a `uint16` needs a change.

`pointer.Event` has four more fields and `pointer.Source` one more value,
`Pen`. Code that switches on `Source` and panics on unknown values needs
a case for it.

`widget.Editor` and `widget.Selectable` have `Hit` and `CaretBounds`, and
`Editor` has `Cut`, for selection handles that a program draws itself.

`font/opentype.Parse` and `ParseCollection` keep using the bytes they are
given, without a copy, so those bytes must not change afterwards.

## Testing

GitHub Actions (`.github/workflows/ci.yml`) runs on every push and pull
request:

- Linux: gofmt, `go vet -composites=false`, `go test ./...` with Mesa's
  software renderer (`EGL_PLATFORM=surfaceless`), the race detector, and a
  `CGO_ENABLED=0` build. Both the newest Go and the oldest that `go.mod`
  allows.
- Windows and macOS: `go test ./...` on the runner itself.
- Builds for windows/arm64, js/wasm, Android (arm64, arm) and iOS.
- Fish's whole test suite, golden screenshots included, on Linux and
  macOS with Loaves from this checkout.

`composites` is off in vet because Gio's code uses unkeyed struct
literals, and fixing them would make changes from Gio harder to bring in.

Input methods on X11 were checked with real IBus and Fcitx5 under Xvfb
(Fish's `tools/imecheck.sh`, which Fish's CI runs): Zhuyin through IBus
and Fcitx5 Chewing and Hangul through IBus reach Fish's text fields, and
Backspace inside a composition works. Stock Gio v0.10.3 passes keys
through without the input method. Results and the manual checks still to
do are in Fish's `docs/support.md`.

Not covered: Japanese input (Mozc stayed in direct input under Xvfb),
the position of the candidate window, input methods and window handling
on Wayland, and the Direct3D and Vulkan back ends on real GPUs.

Pens (`pen-input`, `pen-more`) were tested through their platform-neutral
parts (`app/pen_test.go`, `app/pen_tool_test.go`, `app/x11_pen_test.go`,
`io/input/pen_test.go`). The Windows part was only cross-compiled and the
Android part not compiled, for lack of an NDK; the X11 and Wayland parts
were compiled and the X11 part run without a pen (mouse input still
works); the macOS and iOS parts were not compiled here. All of them need
a run on a device with a pen. Dynamic and custom images were tested
headless with OpenGL (Mesa) and Vulkan (lavapipe); the custom image's
Direct3D 11 part was only cross-compiled, and its Metal part not compiled,
for lack of a Mac.

## Versions

Loaves starts at v0.1.0. Tags follow semantic versioning: while the major
version is zero, breaking changes raise the minor version and other
changes the patch version.

## License

Same as Gio: Unlicense or MIT, see LICENSE. Gio's authors' notices are
kept, and the changes are under the same terms. The packages under `x`
come from gioui.org/x v0.10.3, under the same terms (x/LICENSE).
