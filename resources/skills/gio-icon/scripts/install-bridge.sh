#!/usr/bin/env bash
#
# Install the Gio window-icon bridge, the embedded-artwork package and the
# launcher artifacts into a project, from the templates beside this skill.
#
#   install-bridge.sh --repo /path/to/app                     # default layout
#   install-bridge.sh --repo . --id my-app --bin ./build/bin/my-app
#   install-bridge.sh --repo . --cmd cmd/gio --force          # overwrite
#   install-bridge.sh --repo . --print-wiring                 # snippet only
#
# The Go files carry no project imports - wmicon and appicon are stdlib plus cgo -
# so the copy needs no rewriting: the only project-specific lines are the two
# import paths, which this script prints instead of guessing.
#
# --id is the application id: what app.ID publishes, what StartupWMClass repeats,
# what the generated artifacts are named after. Left out, it is read back from the
# repo - the app.ID literal, else the generator's id constant - so the launcher
# written here cannot disagree with the program. Files are never overwritten unless
# --force is passed, because the reference implementation and this skill can drift.
set -euo pipefail

HERE="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
TEMPLATES="$(cd "$HERE/../templates" && pwd)"

REPO="$PWD"
CMD_DIR="cmd/gio"
WMICON_DIR="internal/wmicon"
ICON_DIR="assets/icons"
APPID=""
BIN=""
FORCE=0
PRINT_ONLY=0

while [ $# -gt 0 ]; do
    case "$1" in
        --repo)         REPO="$2"; shift 2 ;;
        --cmd)          CMD_DIR="$2"; shift 2 ;;
        --wmicon)       WMICON_DIR="$2"; shift 2 ;;
        --icons)        ICON_DIR="$2"; shift 2 ;;
        --id)           APPID="$2"; shift 2 ;;
        --bin)          BIN="$2"; shift 2 ;;
        --force)        FORCE=1; shift ;;
        --print-wiring) PRINT_ONLY=1; shift ;;
        -h|--help)      sed -n '2,19p' "$0"; exit 0 ;;
        *)              echo "unknown option: $1" >&2; exit 2 ;;
    esac
done

[ -d "$REPO" ] || { echo "no such directory: $REPO" >&2; exit 1; }
REPO="$(cd "$REPO" && pwd)"

mod_of() {
    if [ -f "$REPO/go.mod" ]; then
        awk '/^module /{print $2; exit}' "$REPO/go.mod"
    fi
    return 0
}

# The id: named by the caller, or read back from what the repo already publishes,
# so the two files written below and the program can never be written from two
# different answers.
resolve_id() {
    [ -n "$APPID" ] && return 0
    APPID="$(grep -rh 'app\.ID *=' --include='*.go' "$REPO" 2>/dev/null \
             | sed -n 's/.*app\.ID *= *"\([^"]*\)".*/\1/p' | head -1 || true)"
    if [ -z "$APPID" ] && [ -f "$REPO/$ICON_DIR/build.py" ]; then
        APPID="$(sed -n 's/^\(APP_ID\|NAME\) *= *"\([^"]*\)".*/\2/p;' "$REPO/$ICON_DIR/build.py" | head -1)"
    fi
    [ -n "$APPID" ] || APPID="$(basename "$REPO")"
    echo "note  no --id, using \"$APPID\" (from the repo, or its directory name)"
    return 0
}

# Fill a template: @ID@ is the application id, @NAME@ the display name, @EXE@ the
# executable (the product name, which on macOS is a different string from the id
# because an updater looks the bundle's executable up by it).
render() { # render <src> <dst>
    mkdir -p "$(dirname "$2")"
    sed -e "s|@ID@|$APPID|g" -e "s|@NAME@|$DISPLAY_NAME|g" \
        -e "s|@EXE@|$EXEC_NAME|g" -e "s|@COMMENT@|$COMMENT|" \
        -e "s|@EXEC@|$EXEC_LINE|g" "$1" > "$2"
    echo "installed $2"
}

# The launcher entry, so the icon resolves from a menu and on Wayland, where there
# is no property to publish. Its file name is the id: that name is the one copy of
# the answer both an installer and the panel read.
install_desktop() {
    local dir="$REPO/$ICON_DIR/linux" name="$APPID.desktop"
    mkdir -p "$dir"
    if [ -e "$dir/$name" ] && [ "$FORCE" = 0 ]; then
        echo "kept    $dir/$name (exists; --force to overwrite)"
        return 0
    fi
    EXEC_LINE="$APPID"
    if [ -n "$BIN" ]; then
        case "$BIN" in
            */*) [ -e "$BIN" ] || echo "warning: $BIN does not exist yet" >&2
                 # Absolutize only when the path resolves: a build directory that is
                 # not there yet keeps the path the caller wrote rather than turning
                 # into "/basename", which a menu would launch as a root-level file.
                 if abs="$(cd "$(dirname "$BIN")" 2>/dev/null && pwd)"; then
                     EXEC_LINE="$abs/$(basename "$BIN")"
                 else
                     EXEC_LINE="$BIN"
                 fi ;;
            *)   EXEC_LINE="$BIN" ;;
        esac
    fi
    render "$TEMPLATES/linux/app.desktop" "$dir/$name"
}

# The bundle template: CFBundleIconFile names the generated .icns, so a wrong value
# there is a Dock tile with no picture and no error.
install_plist() {
    local dir="$REPO/$ICON_DIR/macos"
    mkdir -p "$dir"
    if [ -e "$dir/Info.plist" ] && [ "$FORCE" = 0 ]; then
        echo "kept    $dir/Info.plist (exists; --force to overwrite)"
        return 0
    fi
    render "$TEMPLATES/macos/Info.plist" "$dir/Info.plist"
}

mod="$(mod_of)"
[ -n "$mod" ] || mod="<module>"
ICON_PKG="$mod/${ICON_DIR#./}/appicon"
WMI_PKG="$mod/${WMICON_DIR#./}"

wiring() {
    cat <<WIRE
// --- 1. pin the application id (in init(), so it beats the toolkit's default) ---
//
// Gio publishes app.ID as the X11 WM_CLASS and the Wayland app_id, and the desktop
// environment resolves the launcher entry - and through it the icon - from that
// name. Its default is the executable name, so a renamed or development build
// matches no entry. Package initialisation runs before main, which is why this
// sits in init().
func init() {
	app.ID = constants.AppID          // the same constant the .desktop file is named for
}

// --- 2. hand the icon over --------------------------------------------------------
//
// Losing it costs the taskbar its picture and nothing else, so a failure is a log
// line. Supported() is a compile-time constant: it says whether this build links
// X11 at all, not whether the session is X11. Set answers ErrUnsupported for a
// session with no X11 window to write to.
func publishWindowIcon(window uintptr) {
	if !wmicon.Supported() {
		return
	}
	if err := wmicon.Set(window, appicon.Rasters(appicon.App)); err != nil &&
		!errors.Is(err, wmicon.ErrUnsupported) {
		log.Printf("window manager icon not set: %v", err)
	}
}

// --- 3. in the event loop, before the switch on the event -------------------------
//
// The id arrives before the first frame, which is the earliest a window manager can
// be told what the icon looks like. The write costs an X round trip, so it goes on
// its own goroutine, and it never repeats.
	var ops op.Ops
	iconPublished := false

	for {
		e := w.Event()

		if !iconPublished {
			if window, ok := x11IconView(e); ok {
				iconPublished = true
				go publishWindowIcon(window)
			}
		}

		switch e := e.(type) {
		// ... existing FrameEvent / DestroyEvent handling
		}
	}

// --- imports ----------------------------------------------------------------------
//
//	"$ICON_PKG"
//	"$WMI_PKG"
WIRE
}

if [ "$PRINT_ONLY" = 1 ]; then wiring; exit 0; fi

resolve_id
DISPLAY_NAME="$(basename "$APPID")"
EXEC_NAME="$DISPLAY_NAME"
COMMENT="Application"
EXEC_LINE="$APPID"

copy() { # copy <src> <dst>
    mkdir -p "$(dirname "$2")"
    if [ -e "$2" ] && [ "$FORCE" = 0 ]; then
        echo "kept    $2 (exists; --force to overwrite)"
        return 0
    fi
    install -m 644 "$1" "$2"
    echo "installed $2"
}

# The generator belongs to the mark, not the bridge: offer a starting point, nothing more.
if [ ! -f "$REPO/$ICON_DIR/build.py" ]; then
    copy "$TEMPLATES/build.py" "$REPO/$ICON_DIR/build.py"
    echo "        set APP_ID to \"$APPID\" and put the mark in it before the first run"
fi

for f in wmicon.go wmicon_stub.go wmicon_x11.go cards_test.go; do
    copy "$TEMPLATES/wmicon/$f" "$REPO/$WMICON_DIR/$f"
done
copy "$TEMPLATES/appicon/appicon.go" "$REPO/$ICON_DIR/appicon/appicon.go"
copy "$TEMPLATES/appicon/appicon_test.go" "$REPO/$ICON_DIR/appicon/appicon_test.go"
for f in iconview_x11.go iconview_other.go winres_test.go; do
    copy "$TEMPLATES/cmd-gio/$f" "$REPO/$CMD_DIR/$f"
done
install_desktop
install_plist

cat <<EOF

Next:
  1. put the mark in $ICON_DIR/build.py (its MARK tables and its layers function),
     set APP_ID = "$APPID", then:
       python3 $ICON_DIR/build.py
  2. paste the wiring into $REPO/$CMD_DIR/main.go:
       $0 --repo $REPO --print-wiring
  3. the two new import paths:
       $ICON_PKG
       $WMI_PKG
  4. name the Windows resource after the .ico the generator writes, in $CMD_DIR:
       //go:generate rsrc -ico ../../$ICON_DIR/$APPID.ico -o icon_windows_amd64.syso
       go generate ./$CMD_DIR && git add $CMD_DIR/icon_windows_amd64.syso
EOF
