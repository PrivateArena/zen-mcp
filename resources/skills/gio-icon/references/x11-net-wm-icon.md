# The X11 bridge: publishing `_NET_WM_ICON` from inside a Gio app

A Gio window carries its class and no face. The toolkit never writes
`_NET_WM_ICON`, the property a panel reads to draw a taskbar button, so a Linux
taskbar can only show a generic tile unless the process writes the property itself.

Wayland offers no property a client may set, so the compositor decides from the
`app_id` and the desktop entry (see
[desktop-identity.md](desktop-identity.md)). Windows and macOS have no runtime
call at all: their icons are build artifacts. **X11 is the only platform where
this code exists, and it is the only platform that needs it.**

## Where the window id comes from

`app.X11ViewEvent` (`gioui.org/app/os_unix.go` in v0.10.1) is

```go
type X11ViewEvent struct {
    Display unsafe.Pointer   // the *Display Gio opened
    Window  uintptr          // the X11 id from XCreateWindow
}
func (x X11ViewEvent) Valid() bool { return x != (X11ViewEvent{}) }
```

Gio sends it as soon as the window exists (`os_x11.go`, right after the window is
created) and an **empty** one when the window is destroyed — that is all `Valid()`
means. On a Wayland session the toolkit reports a `WaylandViewEvent` instead, so an
X11 filter never matches and there is nothing to write to.

Because the toolkit hands the id over, there is nothing to hunt for: no window
enumeration, no class matching, no polling for the map state. The window is mapped
just before the event is queued, so a fast panel may already have drawn its button —
it receives a property-change notification and repaints — but the id arrives well
before the first frame is drawn, which is early enough that the icon is normally set
before anyone looks at it.

## The payload

`_NET_WM_ICON`, type `CARDINAL`, format 32. One property carries every size:

```
[ width ][ height ][ width*height pixels ]  [ width ][ height ][ ... ] ...
```

Each pixel is `0xAARRGGBB`, straight alpha. Two consequences worth knowing before
writing the encoder:

- **Format 32 means the buffer holds C longs, not `uint32`s.** The wire always
  carries 32-bit items, but Xlib strides the *client* buffer by `sizeof(long)` when
  the format says 32. Hand it a `[]uint32` with a count of `len(cards)` on LP64 and
  it reads 8 bytes per element: it takes every other word, keeps going past the end
  of the buffer, and the property comes out full-length and wrong — a corrupted icon
  plus an out-of-bounds read, neither of which looks like the mistake it is.
  Convert to `[]C.ulong` and pass `len(buf)`; the conversion belongs next to the
  call, which is where `publish()` keeps it.
- **Straight, not premultiplied, alpha.** `image.Image.At()` returns premultiplied
  pixels and undoing it loses a bit per channel. Decode PNGs once into
  `*image.NRGBA` (`image/png` already yields that type) and index `Pix` directly;
  re-express anything else with `draw.Draw` into a fresh NRGBA.

One card per size, so the panel picks the one it needs instead of scaling one: ship
16, 24, 32, 48, 64 and 128. The ladder is `MARKS["app"]["embed"]` in
[the generator](icon-pipeline.md); the bridge only packs what it is handed:

```go
func Set(window uintptr, rasters [][]byte) error   // PNGs of one mark, any sizes
func Cards(rasters [][]byte) ([]uint32, error)     // the payload, no X required
```

## Size and budget policy

`MaxEdge = 256` and `MaxWords = 1 << 17`, a 512 KiB ceiling. A property request
carries 65535 4-byte words before Xlib has to split it, so the ceiling sits inside
one request on any server that offers BIG-REQUESTS, which is every current one.

- A raster wider than `MaxEdge` on a side is **dropped rather than published, and
  the call still succeeds**. An oversized icon is a generation mistake; leaving the
  window iconless because of it is a worse outcome. Panels scale down freely, so a
  bigger card buys nothing on the window-manager side of the fence while making
  every reader decode it — the 1024 px master belongs in the *theme*, not here.
- When the budget runs out mid-list, the remaining sizes are left out instead of
  failing the publication.

That is why a caller can hand over `Rasters(App)` without arithmetic: the ceiling is
enforced in one place, and `MARKS` is free to grow. Note which side is illegal —
`Cards` drops anything *over* 256, so the 256 px card the theme wants is legal here,
and the reason to stop the embedded ladder at 128 is that no panel asks for more.

## Connection and error handling

The three rules that keep this from crashing someone's session:

1. **Open your own connection.** `XOpenDisplay(NULL)` from the publishing
   goroutine; do not write through `X11ViewEvent.Display`. The property needs no
   ownership — EWMH expects any client to publish it — and keeping this off the
   display that services the render loop means a discarded error can never be one
   Gio was waiting for. The precondition is `XInitThreads`, which Gio has already
   called by the time a window exists, i.e. by the time the id is in hand.
2. **Install the discard handler once, never restore it.** Xlib `exit()`s on an
   unhandled protocol error, and the window is Gio's, so it can vanish before the
   property lands. The handler must forward to the previously installed handler for
   any display *other* than its own — otherwise it silently swallows the toolkit's
   own diagnostics. Restoring the old handler on exit would clobber whatever was
   installed in the meantime, so the shim keeps it for the life of the process.
   While no connection is open, the saved display pointer is NULL, which routes
   every error to the previous handler: the safe default.
3. **Clear the error flag between a flush and the writes.** Xlib reports errors
   asynchronously; without an `XSync` + reset before `XChangeProperty`, a leftover
   from an earlier round trip is mistaken for a rejected icon. Read
   `XGetErrorText` *while the connection is still open*, because the wording is the
   only way to tell the causes apart: `BadWindow` means the window is gone (a log
   line, nothing more), `BadMatch` means the property already exists with another
   type or format — which is what happens if a toolkit ever publishes it as something
   else — and `BadValue` or `BadAtom` mean the request itself was malformed.

The sequence in `publish()` is therefore: open → intern atom → `XSync` → reset
counter → `XChangeProperty` → `XSync` → read the counter and, if set, the text →
close.

## Failure policy at the call site

Losing the icon costs the taskbar its picture, and an installed desktop entry often
covers the same ground. So:

```go
func publishWindowIcon(window uintptr) {
    if !wmicon.Supported() {                       // compile-time constant
        return
    }
    if err := wmicon.Set(window, appicon.Rasters(appicon.App)); err != nil &&
        !errors.Is(err, wmicon.ErrUnsupported) {    // no X11 window after all
        log.Printf("window manager icon not set: %v", err)
    }
}
```

`wmicon.Set` refuses `window == 0` **before decoding a single pixel**, so a Wayland,
Windows or macOS build pays nothing. `ErrNoDisplay` and `ErrNoRaster` are equally
harmless — no panel could be reached, or nothing usable was handed over.

In the event loop: publish **once**, **off** the loop. The write costs a real X
round trip (two `XSync`s), so it has no business delaying a frame:

```go
iconPublished := false
for {
    e := w.Event()
    if !iconPublished {
        if window, ok := x11IconView(e); ok {
            iconPublished = true
            go publishWindowIcon(window)
        }
    }
    switch e := e.(type) { /* FrameEvent, DestroyEvent as before */ }
}
```

Keep the type assertion in its own file pair so the loop compiles on hosts where
`app.X11ViewEvent` does not exist (js/wasm, Android, Windows, macOS):

```go
//go:build (linux && !android) || freebsd || openbsd
func x11IconView(e event.Event) (uintptr, bool) {
    view, ok := e.(app.X11ViewEvent)
    if !ok || !view.Valid() {
        return 0, false
    }
    return view.Window, true
}
```

## Build tags

The package splits in three: a portable file (`Cards`, `Set`, errors, constants),
the X11 file, and a stub whose constraint is the **exact negation** of the X11 one:

```
X11:  ((linux && !android) || freebsd || openbsd) && !nox11 && cgo
stub: !(((linux && !android) || freebsd || openbsd) && !nox11 && cgo)
```

Each half defines `const supported`, so the pair must never both apply (duplicate
symbol) and never neither (`supported` undefined). `supported` being a *compiled*
constant, rather than a runtime probe, is what lets a caller return before it
decodes rasters it could never publish.

Verified against gioui.org v0.10.1 with the templates installed: plain Linux with
cgo and `pkg-config x11` compiles the X11 path; `CGO_ENABLED=0`, `GOOS=windows`,
`GOOS=darwin` and `go build -tags nox11` on Linux all compile the stub.

## Testing without a display

Pack the cards in a file with no X dependency and the payload is testable
everywhere, which is where the interesting bugs are:

- card header is exactly `[w][h]` followed by `w*h` words, for each raster;
- every size survives, in order (a broken header makes the WM skip the whole set);
- palette and truecolour PNGs take the generic pixel path and must come out the same
  as an NRGBA one;
- garbage input is a named error, not an empty property;
- an oversized raster is dropped and every published side stays legal;
- nothing usable left → `ErrNoRaster`, never an empty property written over a good
  icon;
- past the budget the remaining sizes are dropped rather than the call failing;
- `Set(0, …)` refuses before any decoding.

Only the handful of lines that talk to the server stay untested, and
`scripts/x11-icon.sh` checks those on a live window:

```sh
$ scripts/x11-icon.sh my-app --expect assets/icons/appicon
expecting the 'app' mark from assets/icons/appicon
window 153092097 (my-app): _NET_WM_ICON published at 16,24,32,48,64,128 px
```

## Wayland: the same code, and no property to write

Wayland has no window property a client may set. The compositor resolves an icon
from the `app_id` plus the installed desktop entry, so the whole Wayland story is
[the identity chain](desktop-identity.md) and nothing else.

That is not an excuse for a special case in the caller, because the shape of the
code already handles it: on a Wayland session Gio reports a `WaylandViewEvent`, the
X11 filter never matches, and `publishWindowIcon` is never reached. If it is reached
with a zero window — a hybrid session, a toolkit change — `Set` answers
`ErrUnsupported` before decoding a pixel.

What does *not* change is `Supported()`: it reports whether this build links X11,
which a Linux binary does whatever the session is. So test the session type through
the window id, never through `Supported()`, and do not "fix" Wayland by writing the
property anyway: the compositor is not listening, and there is no error to see.
