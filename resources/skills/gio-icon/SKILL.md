---
name: gio-icon
description: Give a Gio (gioui.org) desktop application a real icon on the taskbar, in the launcher, in the installer and inside its own windows. Use whenever a Gio app shows a generic tile, when asked to design or generate an app icon, to publish _NET_WM_ICON on X11, to build a .syso/.icns/.ico for a Gio binary, or to make a Linux .desktop entry and hicolor icon set resolve it. Covers mark design by delegated subagent, one parametric generator for every format, the X11 icon bridge, and the identity chain that makes build-time platforms agree.
framework: gio
triggers:
  - gio icon
  - taskbar icon
  - net wm icon
  - app icon
---

# Gio application icon

A Gio window carries its class and no face: the toolkit sets `WM_CLASS`/`app_id`
and never writes `_NET_WM_ICON`, never embeds a resource, never resolves a theme
name. So an icon is five separate jobs, and every one of them fails by showing a
generic tile *silently* — no error, no log line, nothing to grep.

| Platform | Where the icon lives | How it goes wrong |
| :-- | :-- | :-- |
| Linux/X11 | `_NET_WM_ICON`, written by the running app | nothing writes it, so only an installed entry has an icon |
| Linux/Wayland | the desktop entry + installed hicolor theme | a name mismatch (`app_id` ≠ `StartupWMClass` ≠ `Icon=`) resolves to a placeholder |
| Windows | the `.syso` resource **numbered 1** | Gio's `LoadImage` error is discarded; wrong id = generic tile forever |
| macOS | the `.icns` inside the `.app` bundle | a bare binary from a terminal can never have an icon |
| Inside the app | embedded PNGs (`appicon`) | a stale embedded raster ships the old artwork and compiles fine |

The reference implementation for all of this is the Valkyrie project:
`/media/jang/home/Deve/zen-valkyrie` — `internal/wmicon` (the X11 bridge),
`assets/icons` (the parametric generator), `cmd/gio` (the wiring). Everything in
`templates/` here came from it, so read the code when a doc is not enough.

## Find the scripts

`$S` below means this skill's `scripts/` directory — the loader prints its
absolute path among the skill's referenced files.

```sh
S=<skill-dir>/scripts
command -v rsvg-convert >/dev/null || echo "install librsvg2-bin first: nothing renders without it"
```

| What | Where |
| :-- | :-- |
| The generator to copy into a project | `templates/build.py` |
| The Go bridge, the embed package, the pinned tests | `templates/wmicon/`, `templates/appicon/`, `templates/cmd-gio/` |
| Survey / install / render / crop / verify | `scripts/audit.sh`, `install-bridge.sh`, `contact.py`, `crop-mark.py`, `x11-icon.sh` |
| Why each rule exists | `references/`, one file per concern |

## Phase 0 · Survey before designing

```sh
$S/audit.sh /path/to/app          # names, staleness, sizes, .syso, desktop entry
```

It answers which phases are actually needed: no `.desktop` entry and no hicolor
tree → phase 5; `.syso` missing → phase 5; rasters stale → phase 2; no bridge →
phases 3–4. Fixing the identity chain of an app that already has artwork is often
the whole job, and costs one commit.

## Phase 1 · Design the mark (delegated, never in this context)

Candidate marks are coordinates, and most of them get thrown away: a round of five
candidates is a few thousand tokens of numbers plus five images. Generate them where
they will not be kept.

- **Trace route** — the mark only has to *look* right (no parameterisation).
  Hand the tracer something to look at — an emoji, an existing logo, a sketch,
  a stock icon — and it draws the paths: `$M/modchip svg run text:🦀 -o cand-1.svg`
  for `$M` = the llama-modchip checkout. One JSON line + one PNG per candidate,
  zero path data in any transcript. Commands, error codes and the
  look-don't-read verification loop are in the `svg-gen` skill
  (`zskill -a get -i svg-gen`).
- **Vector route** — the mark must be *parametric* (one generator drives every
  format/size, which is what a traced file cannot give you). Delegate Brief 1
  from [`references/subagent-briefs.md`](references/subagent-briefs.md): it
  writes `cand-*.svg`, renders and judges its own sheet, and reports back the
  sheet path plus the winner's geometry (or its path, if the mark is not
  naturally parametric).
  Trace a candidate from the raster route and *re-draw* the winner by hand if
  you need both: tracing decides the shape cheaply, the generator owns it.
- **Crop route** — the app has artwork worth keeping. Brief 2: it chooses the region
  with `$S/crop-mark.py`, checks it at 16 px, and returns the master PNG.
- Either way the caller looks at **one** sheet, the one the subagent named. If it
  named none, make one here — never read five candidates:

```sh
$S/contact.py --label --out /tmp/marks/sheet.png /tmp/marks/cand-*.svg
read /tmp/marks/sheet.png          # rows = 16,24,32,48,64,128; columns = candidates
```

Judge the 16 px row first; it is the size that decides whether the mark works. The
rules behind that judgement (two tones not two colours, ink-box crop, detail
budget, why strokes vanish) are in
[`references/mark-design.md`](references/mark-design.md).

What comes back is a path to the sheet plus either a `MARK` block's worth of numbers
or one master PNG — and nothing else. The rejected candidates stay in the subagent's
context, where they cost a turn instead of the rest of the session.

## Phase 2 · One generator, every format

Copy `templates/build.py` to `assets/icons/build.py` (phase 3's installer does it
for you if the repo has none), set `APP_ID`, and put the chosen mark in the two
places that hold a mark: the tables between the `MARK` markers, and the `layers`
functions that turn them into `(fill, path, points)`. Or skip both and point that
mark's `"raster"` key at the master from phase 1. Then:

```sh
python3 assets/icons/build.py --preview        # svg, hicolor tree, .ico, .icns, appicon/
read assets/icons/preview-app.png
```

That single command derives every artifact from the same numbers, so Windows,
macOS, Linux and the binary can never show four different pictures. The geometry is
worth the extra care: a hand-tuned SVG looks right at 256 px and falls apart at
16, while a parametric mark can be re-fitted per size. Anatomy, tables, and the two
`rsvg-convert` limits that bite:
[`references/icon-pipeline.md`](references/icon-pipeline.md).

## Phase 3 · Carry the artwork in the binary, add the bridge

```sh
$S/install-bridge.sh --repo /path/to/app
```

Installs `internal/wmicon` (portable packing + X11 publish + stub + payload tests),
`assets/icons/appicon` (the embed package and its pinned size test), the
`iconview_*.go` event filters, and the `winres_test.go` that reads the Windows
resource back. It also writes `assets/icons/linux/<id>.desktop` and
`assets/icons/macos/Info.plist` from the templates, with the id it was given, so the
name chain starts out agreeing instead of being three files to remember. The Go files
carry no project imports, so the copy needs no rewriting; the script prints the two
import paths and refuses to overwrite.

Why the package is split this way — and why the X11 file needs its own X
connection, its own error-handler chaining, `MaxEdge`/`MaxWords` budgets, and a
stub whose build tag is the exact negation — is
[`references/x11-net-wm-icon.md`](references/x11-net-wm-icon.md).

## Phase 4 · Wire it into the event loop

```sh
$S/install-bridge.sh --repo /path/to/app --print-wiring
```

Four edits, all of them in the doc-comment style the reference project uses:

1. `init()` pinning `app.ID` — otherwise a renamed or development build publishes
   its executable name and matches no entry.
2. `publishWindowIcon(window)` — log-only on failure, since losing it costs a
   picture and nothing else.
3. `iconPublished` flag plus `x11IconView(e)` **before** the event `switch`: the id
   arrives before the first frame, so the property lands on a window no panel has
   painted yet.
4. `go publishWindowIcon(window)` — the write costs an X round trip and must not
   block a frame; it runs at most once per process.

On Wayland the filter never matches, so `Set` is handed a zero window and refuses
before decoding a pixel. Note that `Supported()` is a *compile-time* answer about
linking X11, not about the session: on a Linux Wayland desktop it is still true, and
the window id is what saves the path. On Windows and macOS it is false, and phases 3
and 4 cost one comparison each.

## Phase 5 · The identity chain (build-time platforms)

[`references/desktop-identity.md`](references/desktop-identity.md) has the contract,
the `.desktop` fields and installer commands, the `rsrc` line, the bundle, and the
three pinned tests: `appicon_test.go` and `winres_test.go` ship in `templates/` and
the installer places them, while `appid_test.go` is a recipe in that file — it walks
the name chain (`app.ID`, entry file name, `StartupWMClass`, `Icon`, the theme tree,
the `.ico`/`.icns`, `CFBundleIconFile`) because a rename otherwise breaks the icon
exactly when it ships.

The name is the whole story here: one `AppID` constant, and every artifact named
after it. Nothing verifies this chain at runtime, so a rename breaks the icon the
moment the next version ships.

## Phase 6 · Verify

| Command | What it proves |
| :-- | :-- |
| `$S/audit.sh .` | names agree; re-running the generator produces rasters byte-identical to the committed ones; sizes legal; the `.syso` named in `go:generate` is committed and arch-named |
| `python3 assets/icons/build.py` | `check()` fails if the *names* on disk disagree with the tables (content is the audit's job) |
| `go test ./assets/icons/appicon ./internal/wmicon ./cmd/gio` | the pinned contracts: embedded set, payload layout, resource id 1 |
| `$S/x11-icon.sh <app-id> --expect assets/icons/appicon` | the property is on the live window, at the expected sizes |
| `read assets/icons/preview-app.png` | the 16 px column is still recognisable, on dark *and* light |

`audit.sh` regenerates into a scratch directory rather than comparing mtimes, because
a `git clone` stamps every file with the same second and a timestamp comparison would
call a fault on a repository that is in step.

## Do not

- **Do not paste generated SVG/PNG into the conversation.** The files are the
  artifact; look at one sheet instead.
- **Do not ship one 256 px card to the window manager.** Send the ladder
  (16,24,32,48,64,128); a panel picks a card rather than scaling one.
- **Do not write the property through Gio's `Display`.** Use your own connection and
  chain foreign-display X errors to the previous handler, or a discarded error
  becomes a Gio that stops making sense.
- **Do not restore the previous X error handler** on exit: whatever was installed in
  the meantime would be clobbered.
- **Do not `//go:embed "*-*.png"`.** Per-mark globs keep a stray raster from silently
  changing the payload of every consumer.
- **Do not regenerate by hand.** Edit the numbers, re-run the generator, commit the
  outputs; a hand-edited PNG is gone the next time anyone runs the script.
- **Do not conclude the icon is broken** on Xfce without logging out: the theme cache
  outlives the install.
- **Do not trust a screenshot of an already-open window.** The property belongs to
  the window, so an old one keeps an old icon: relaunch, run `x11-icon.sh`, then look.
- **Do not let a subagent paste SVG source into its report.** The deliverable is a
  file path and a sheet; the text of a rejected candidate is dead weight here.
