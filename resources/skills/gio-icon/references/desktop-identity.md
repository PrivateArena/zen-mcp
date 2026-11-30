# The identity chain: one name, five artifacts

Every platform resolves an icon by *name*, and every one of them fails silently
when the name drifts. The name is decided once, in Go, and repeats in build
artifacts no compiler looks at.

```
                 constants.AppID          (one Go constant)
                        │
     ┌──────────────────┼───────────────────┬──────────────────────┐
     ▼                  ▼                   ▼                      ▼
app.ID            <AppID>.desktop     <AppID>.ico → .syso   <AppID>.icns → .app
X11 WM_CLASS      StartupWMClass=     Gio loads resource    CFBundleIconFile
Wayland app_id    Icon=<AppID>        id 1 for its class    inside the bundle
     │                  │                   │                      │
     └──────────► the panel matches the window to the entry, then draws Icon= ◄──┘
```

`scripts/audit.sh` walks this chain textually: it reads the Go constant, the desktop
entry's fields, the `go:generate` line, and the names on disk, and reports every
place they disagree. The three names that must be one string are the file name of
the `.desktop` entry, `StartupWMClass`, and `Icon` — the first two pair a window to
an entry, the third names the icon the theme must contain.

## Linux: install the theme, register the entry

The entry resolves the *window*; the hicolor theme resolves the *name*. Both have
to exist, and `Icon=` must be a bare name (`Icon=my-app`), not a path: a path works
in some shells and breaks in panels that resolve through the theme only.

```
~/.local/share/icons/hicolor/<size>x<size>/apps/my-app.png    (16 … 1024)
~/.local/share/icons/hicolor/scalable/apps/my-app.svg
~/.local/share/applications/my-app.desktop
```

```sh
XDG="${XDG_DATA_HOME:-$HOME/.local/share}"
mkdir -p "$XDG/icons" "$XDG/applications"
cp -r assets/icons/hicolor "$XDG/icons/"
cp assets/icons/linux/my-app.desktop "$XDG/applications/"
sed -i "s|^Exec=.*|Exec=$PWD/build/bin/my-app|" "$XDG/applications/my-app.desktop"
# hicolor itself comes from the system: only refresh a cache this install can own,
# and only if it has the index.theme that a copied generated tree does not have.
[ -f "$XDG/icons/hicolor/index.theme" ] && gtk-update-icon-cache -q "$XDG/icons/hicolor"
command -v update-desktop-database >/dev/null && update-desktop-database "$XDG/applications"
exit 0
```

- Derive the application id from the entry's own file name inside the installer. It
  is the one copy of the name that both the installer and the panel read, so
  deriving it makes a rename impossible to get half-way.
- `Exec=` takes any launcher command line; for a Gio build point it at the `cmd/gio`
  binary, absolutely pathed.
- **Xfce and friends cache icon themes.** After installing, log out and in again
  before concluding anything is broken; `gtk-update-icon-cache` refreshes the theme,
  not the panel's already-painted buttons.
- A system-wide install is the same two trees under `/usr/share`.
- Wayland reads the same two files. Nothing else about this document changes, except
  that there is no runtime publication to fall back on.

## Windows: the icon is a resource, not a call

`gioui.org/app/os_windows.go` does this:

```go
const iconID = 1                                    // os_windows.go:74
icon, _ := windows.LoadImage(hInst, iconID, windows.IMAGE_ICON, 0, 0, …)
```

The error is discarded. So the entire contract is *"the committed `.syso` defines a
group icon numbered 1"*, and the failure mode is a generic tile that no log,
build, or test mentions:

```sh
go install github.com/akavel/rsrc@latest
cd cmd/gio && go generate ./...            # → icon_windows_amd64.syso — commit it
GOOS=windows GOARCH=amd64 go build -o build/bin/App.exe ./cmd/gio
```

```go
//go:generate rsrc -ico ../../assets/icons/my-app.ico -o icon_windows_amd64.syso
```

- `rsrc` numbers the *first group icon it writes* as 1, which is why the generated
  file is right by construction and wrong only if someone regenerates it with a
  different tool or adds other resources first.
- **Keep the architecture in the file name.** A bare `icon_windows.syso` is linked
  into every Windows build, and a COFF object of the wrong machine fails the link
  with a message that says nothing about icons. The Go tool picks the file by its
  `GOOS_GOARCH` name suffix — `icon_windows.syso` matches every Windows
  architecture, `icon_windows_amd64.syso` matches one.
- The `.ico` covers 16–256 px, which is also what supplies the small title-bar icon;
  256 px is stored as a PNG payload inside the `.ico`, as Explorer expects.
- Cross-building the `.syso` needs no Windows: `rsrc` is a Go program, and the file
  is only linked when the target OS is Windows.

## macOS: the icon is a bundle, not a call

The Dock reads `CFBundleIconFile`, so a bare binary run from a terminal can never
carry its own face. `install-bridge.sh` writes `assets/icons/macos/Info.plist` with
`CFBundleIconFile` set to the id, so the two names that have to agree start out
agreeing; `__VERSION__` is the one token left to substitute when assembling.

The `.icns` carries one chunk per size that has a type code — 16, 32, 64, 128, 256,
512, 1024 (`icp4`…`ic14`) — so 24 px and 48 px exist in the theme and the `.ico` but
not in the bundle, which is fine: the Dock asks for 128 or 256 and scales on Retina,
where those chunks are what it reads. For a Retina tile the `.icns` is what matters —
not the embedded PNGs, which nothing on macOS ever reads.

```sh
APP=build/bin/MyApp.app
mkdir -p $APP/Contents/MacOS $APP/Contents/Resources
cp build/bin/MyApp          $APP/Contents/MacOS/
cp assets/icons/my-app.icns $APP/Contents/Resources/
sed "s|__VERSION__|$(git describe --tags)|" assets/icons/macos/Info.plist > $APP/Contents/Info.plist
printf 'APPL????' > $APP/Contents/PkgInfo
# The plist has to be in place before the signature, and an ad-hoc signature is
# enough for a locally built bundle; a Developer ID, when present, is picked up here.
codesign --force --deep --sign - $APP
```

Assembling the bundle before writing `Info.plist`, or signing before copying the
icon in, produces a bundle whose tile only appears after the signature is stripped.

Two names, two consumers: `CFBundleIconFile` is the *mark* (`my-app`),
`CFBundleExecutable` is what an updater and the Dock call the *product* (`MyApp`).
If a self-updater replaces whole bundles by executable name, the bundle directory and
the executable must keep that product name even when the app id differs.

## The three tests that make this safe

Nothing else catches a drifted name, so pin them. Each one exists because the
failure it prevents produces no symptom a machine can see.

**Embedded size set** (`appicon_test.go`, shipped by the installer). It repeats the
generator's `embed` table as literals: a test that asked the generator for its own
sizes would still pass after a stale regeneration, which is the only bug worth
catching here.

**The name chain** (`internal/constants/appid_test.go`). Assert, with messages that
name the command that fixes them:

- `assets/icons/linux/<AppID>.desktop` exists;
- its `StartupWMClass` and `Icon` equal `AppID`;
- `hicolor/16x16/apps/<AppID>.png`, `48x48`, and `scalable/apps/<AppID>.svg` exist;
- `<AppID>.ico` and `<AppID>.icns` exist (Windows and macOS reference them by name);
- `Info.plist`'s `CFBundleIconFile` equals `AppID` and its `CFBundleExecutable`
  equals the product name the updater looks for.

**The Windows resource id** (`cmd/gio/winres_test.go`, shipped by the installer). It
reads the committed `.syso`'s COFF section table, walks the `.rsrc` directory tree
and fails unless there is exactly one `RT_GROUP_ICON` (type 14) entry with id 1 and
at least one `RT_ICON` (type 3) image behind it. Offsets in a resource directory are
relative to the start of the section, and the high bit of an offset marks a nested
directory rather than a leaf — that is the whole parser. It runs on any host,
because the file is committed from Linux and consumed on Windows.

`scripts/audit.sh` reports the same problems in prose for a repo that does not have
the tests yet; the tests are what keep the repo from regressing afterwards.

## Starting from scratch

In order, because each step names the next:

1. Pick the id (`my-app`) and put it in one Go constant; assign `app.ID` from it in
   `init()`.
2. Name the generated files after it (the generator's `APP_ID`, the `.desktop` file,
   the `.ico`, the `.icns`).
3. Install with the id derived from the entry's file name.
4. Write the chain test so a rename is a build failure, not a bug report.
5. `go generate ./...` for the Windows resource; keep the architecture in its name.
