#!/usr/bin/env bash
#
# Audit an application's icon chain: what is missing, what is stale, what is
# about to fail silently.
#
#   audit.sh                      # audit the current directory as a repo
#   audit.sh /path/to/app
#   audit.sh /path/to/app --icons assets/icons
#
# Checks, in the order a failure bites: the toolchain; the identity name across the
# Go constant, the desktop entry, the theme tree and the containers; whether the
# generated artifacts still match the generator; the rasters the binary actually
# embeds; the bridge files, their build tags and the wiring in the entry point; the
# Windows resource the go:generate line promises.
#
# Exit status: 0 nothing failed, 1 something failed, 2 could not audit.

set -uo pipefail

REPO="."
case "${1:-}" in
    ''|-*) ;;                       # no directory, or a flag comes first
    *) REPO="$1"; shift ;;
esac
ICONS=""
while [ $# -gt 0 ]; do
    case "$1" in
        --icons)  ICONS="$2"; shift 2 ;;
        -h|--help) sed -n '2,16p' "$0"; exit 0 ;;
        *) shift ;;
    esac
done
[ -d "$REPO" ] || { echo "no such directory: $REPO" >&2; exit 2; }
REPO="$(cd "$REPO" && pwd)"

fails=0 warns=0
ok()   { printf 'ok   %s\n' "$*"; }
warn() { printf 'warn %s\n' "$*"; warns=$((warns + 1)); }
fail() { printf 'FAIL %s\n' "$*"; fails=$((fails + 1)); }
head_() { printf '\n== %s\n' "$*"; }

# Locate the icon directory unless it was named.
if [ -z "$ICONS" ]; then
    for d in assets/icons assets/icon icons; do
        [ -d "$REPO/$d" ] && { ICONS="$d"; break; }
    done
fi
[ -d "$REPO/$ICONS/." ] || { ICONS=""; }

# ------------------------------------------------------------------------ toolchain
head_ "toolchain"
if command -v rsvg-convert >/dev/null 2>&1; then
    ok "rsvg-convert $(rsvg-convert --version 2>&1 | head -1 | awk '{print $NF}')"
else
    fail "rsvg-convert missing: no PNG, .ico or .icns can be rendered (install librsvg2-bin)"
fi
command -v python3 >/dev/null 2>&1 && ok "python3 $(python3 -V 2>&1 | awk '{print $2}')" \
    || fail "python3 missing: the generator cannot run"
command -v go >/dev/null 2>&1 && ok "go $(go env GOVERSION 2>/dev/null)" \
    || warn "go missing: the pinned tests cannot be run from here"
if command -v pkg-config >/dev/null 2>&1 && pkg-config --exists x11 2>/dev/null; then
    ok "x11 headers present: this host compiles the bridge's X11 path"
else
    warn "no x11 pkg-config here: the bridge compiles to its stub on this host, so nothing"
    warn "     is published at runtime even though the code is correct"
fi

if [ -z "$ICONS" ]; then
    fail "no icon directory (looked for assets/icons, icons): pass --icons <dir>"
    printf '\naudit: %d failure(s)\n' "$fails"; exit 1
fi
ok "icon directory $ICONS"

# -------------------------------------------------------------------- the generator
head_ "generator and identity name"
GEN=""
for f in "$REPO/$ICONS"/*.py; do
    [ -f "$f" ] || continue
    grep -q 'def svg_of\|write_icns\|<svg' "$f" 2>/dev/null && { GEN="$f"; break; }
done
GEN_ID=""
if [ -z "$GEN" ]; then
    fail "$ICONS holds no generator script: the artifacts have no source of truth (copy templates/build.py)"
else
    GEN="${GEN#$REPO/}"
    ok "generator $GEN"
    GEN_ID="$(sed -n 's/^\(APP_ID\|NAME\|ICON_ID\) *= *"\([^"]*\)".*/\2/p;' "$REPO/$GEN" | head -1)"
    [ -n "$GEN_ID" ] && ok "it generates artifacts named \"$GEN_ID\"" \
        || warn "$GEN names no application id constant to compare against"
fi

# The id the window is published under, and what the entry says.
# The right-hand side of the assignment, whether it is a literal or a qualified
# constant. Ids contain hyphens, so the value is taken to the end of the field
# rather than matched against an identifier class that would stop at the first one.
GO_ID="$(grep -rh 'app\.ID *=' --include='*.go' "$REPO" 2>/dev/null \
        | sed -n 's/.*app\.ID *=//p' \
        | sed -e 's|//.*||' -e 's/^[[:space:]]*//' -e 's/[[:space:]},].*//' \
        | head -1)"
APP_ID=""
if [ -z "$GO_ID" ]; then
    fail "no app.ID assignment: Gio publishes the executable name, so a renamed or development build matches no entry"
else
    case "$GO_ID" in
        \"*|\'*) APP_ID="$(printf '%s' "$GO_ID" | tr -d "\"'")" ;;
        *)   name="${GO_ID##*.}"
             APP_ID="$(grep -rn "$name *= *\"" --include='*.go' "$REPO" 2>/dev/null \
                      | sed -n 's/.*"\([^"]*\)".*/\1/p' | head -1)" ;;
    esac
    ok "app.ID is pinned to $GO_ID${APP_ID:+ (= \"$APP_ID\")}"
fi

DESK="$(find "$REPO" -maxdepth 5 -name '*.desktop' -not -path '*/node_modules/*' 2>/dev/null | head -1)"
if [ -z "$DESK" ]; then
    warn "no .desktop entry in the repo: a menu launch shows a placeholder, and Wayland has"
    warn "     no property to publish, so the entry is the only route there"
else
    d="${DESK#$REPO/}"
    base="$(basename "$DESK" .desktop)"
    wm="$(sed -n 's/^StartupWMClass=\(.*\)/\1/p' "$DESK" | head -1)"
    ic="$(sed -n 's/^Icon=\(.*\)/\1/p' "$DESK" | head -1)"
    [ "$base" = "$wm" ] && ok "$d: StartupWMClass matches its file name ($base)" \
        || fail "$d: StartupWMClass is '$wm' but the file is '$base.desktop': the panel will not match the window to this entry"
    [ "$wm" = "$ic" ] && ok "$d: Icon and StartupWMClass agree ($ic)" \
        || fail "$d: Icon '$ic' != StartupWMClass '$wm': the entry resolves to a missing or wrong icon"
    [ -z "$APP_ID" ] || [ -z "$wm" ] || [ "$APP_ID" = "$wm" ] \
        || fail "app.ID \"$APP_ID\" != StartupWMClass \"$wm\""
    [ -z "$GEN_ID" ] || [ -z "$ic" ] || [ "$GEN_ID" = "$ic" ] \
        || fail "the generator writes \"$GEN_ID\" but the entry asks for \"$ic\": the theme has no such icon"
fi

# ------------------------------------------------- artifacts in step with generator
head_ "generated artifacts"
if [ -n "$GEN" ]; then
    # Content, not mtime: a fresh clone stamps every file with the same second, so
    # "generator is newer" calls a fault on a repository that is perfectly in step.
    # Regenerating into a scratch directory and comparing bytes is the check that can
    # actually see a mark whose numbers changed while its rasters stayed behind.
    scratch="$(mktemp -d 2>/dev/null || true)"
    if [ -z "$scratch" ]; then
        warn "no scratch directory: skipped the regeneration check"
    elif ! python3 "$REPO/$GEN" --out "$scratch" >/dev/null 2>&1; then
        warn "$GEN does not accept --out, so the audit cannot re-derive the artifacts to compare"
    else
        drift=""; nfiles=0
        for f in "$REPO/$ICONS"/appicon/*.png; do
            [ -e "$f" ] || continue
            b="$(basename "$f")"
            [ -f "$scratch/appicon/$b" ] || { drift="$drift appicon/$b(gone)"; continue; }
            nfiles=$((nfiles + 1))
            cmp -s "$f" "$scratch/appicon/$b" || drift="$drift appicon/$b"
        done
        if [ -n "$drift" ]; then
            fail "on disk but not what $GEN produces now:$drift"
            echo "     regenerate and commit: python3 $GEN"
        elif [ "$nfiles" -gt 0 ]; then
            ok "$nfiles regenerated rasters are byte-identical to the committed ones"
        fi
        for want in "$GEN_ID.svg" "$GEN_ID.ico" "$GEN_ID.icns"; do
            [ -e "$REPO/$ICONS/$want" ] || [ -z "$GEN_ID" ] || continue
            [ -f "$scratch/$want" ] || continue
            cmp -s "$REPO/$ICONS/$want" "$scratch/$want" \
                && ok "$want matches the generator" \
                || fail "$want is stale (it differs from a fresh run of $GEN)"
        done
    fi
    [ -n "$scratch" ] && rm -rf "$scratch"
else
    warn "no generator to re-derive from: cannot tell a stale artifact from a fresh one"
fi

# ----------------------------------------------------------------- embedded rasters
head_ "embedded rasters"
APPICON=""
[ -d "$REPO/$ICONS/appicon" ] && APPICON="$ICONS/appicon"
if [ -z "$APPICON" ]; then
    fail "$ICONS/appicon missing: the binary carries no artwork, so the bridge has nothing to publish"
else
    go_src="$(find "$REPO/$APPICON" -name '*.go' ! -name '*_test.go' 2>/dev/null | sort | head -1)"
    # The directive itself, not a doc comment that happens to mention it.
    pats="$(sed -n '/^\/\/go:embed /s/^\/\/go:embed *//p' "$go_src" 2>/dev/null | tr ',' ' ' | tr -d '"')"
    [ -n "$pats" ] && ok "embeds $pats" || fail "no //go:embed directive in $APPICON"
    empty=""
    for p in $pats; do
        n="$(ls "$REPO/$APPICON"/$p 2>/dev/null | wc -l)"
        [ "$n" -gt 0 ] || empty="$empty $p"
    done
    [ -z "$empty" ] || fail "every pattern must match a file: $empty matches nothing and //go:embed will not build"
    overs="$(python3 - "$REPO/$APPICON" <<'PY2'
import os, struct, sys
d = sys.argv[1]
for f in sorted(os.listdir(d)):
    if not f.endswith(".png"):
        continue
    raw = open(os.path.join(d, f), "rb").read()
    if raw[:8] != b"\x89PNG\r\n\x1a\n" or len(raw) < 26:
        continue
    w, h = struct.unpack(">II", raw[16:24])
    if w > 256 or h > 256:            # wmicon.MaxEdge
        print("%s(%dx%d)" % (f, w, h))
PY2
)"
    [ -z "$overs" ] && ok "no embedded raster exceeds the 256 px the property publishes" \
        || warn "beyond MaxEdge, so wmicon drops them: $overs"
fi

# ------------------------------------------------------------------- bridge, wiring
head_ "the bridge and its wiring"
WMI=""
for d in "$REPO/internal/wmicon" "$REPO/pkg/wmicon" "$REPO/wmicon"; do
    [ -d "$d" ] && { WMI="$d"; break; }
done
[ -n "$WMI" ] || WMI="$(find "$REPO" -maxdepth 4 -type d -name 'wmicon' 2>/dev/null | head -1)"
if [ -z "$WMI" ]; then
    fail "no wmicon package: nothing publishes the icon to the window manager (scripts/install-bridge.sh)"
else
    w="${WMI#$REPO/}"
    miss=""
    for f in wmicon.go wmicon_stub.go wmicon_x11.go; do
        [ -f "$WMI/$f" ] || miss="$miss $f"
    done
    [ -z "$miss" ] && ok "$w holds the portable file, the X11 file and the stub" \
                  || fail "$w is missing:$miss"
    x11tag="$(grep -m1 '^//go:build' "$WMI/wmicon_x11.go" 2>/dev/null | sed 's|//go:build *||')"
    stubtag="$(grep -m1 '^//go:build' "$WMI/wmicon_stub.go" 2>/dev/null | sed 's|//go:build *||')"
    if [ -z "$x11tag" ] || [ -z "$stubtag" ]; then
        fail "$w: one of the two files has no //go:build line, so a build gets one definition of supported or two"
    elif [ "$stubtag" = "!($x11tag)" ]; then
        ok "the build tags are exact negations of each other"
    else
        fail "the tags are not a negated pair: X11 [$x11tag] stub [$stubtag] - a build can compile neither or both"
    fi
    [ -f "$WMI/cards_test.go" ] && ok "the payload has a test that runs without a display" \
        || warn "$w has no cards_test.go: the card layout is only checked on a live window"
fi

MAIN=""
for f in $(grep -rl 'func main' --include='*.go' "$REPO" 2>/dev/null); do
    case "$f" in *_test.go) continue ;; esac
    if grep -q 'wmicon\.Set\|x11IconView\|app\.Window' "$f"; then MAIN="$f"; break; fi
    [ -z "$MAIN" ] && MAIN="$f"
done
if [ -z "$MAIN" ]; then
    warn "no main() found: cannot check the wiring"
else
    m="${MAIN#$REPO/}"
    grep -q 'x11IconView\|X11ViewEvent' "$MAIN" \
        && ok "$m takes the window id from the toolkit's view event" \
        || fail "$m never reads X11ViewEvent: the id is not taken, so there is nothing to publish to"
    grep -q 'wmicon\.Set' "$MAIN" \
        && ok "$m calls wmicon.Set" \
        || fail "$m never calls wmicon.Set: the property stays empty"
    grep -Eq 'iconPublished|sync\.Once|once\.' "$MAIN" \
        && ok "publication is guarded to run once" \
        || warn "$m has no once-guard: the property is rewritten on every event"
    grep -Eq 'go +publishWindowIcon|go func' "$MAIN" \
        && ok "the write runs off the event loop" \
        || warn "$m writes the property on the event loop: that costs an X round trip per frame"
fi
iv="$(find "$REPO" -name 'iconview_*.go' 2>/dev/null | wc -l)"
[ "$iv" -ge 2 ] && ok "$iv build-tagged view-event helpers (one real, one false)" \
    || warn "no iconview_<os>.go pair: the event loop is compiled against a type that may not exist there"

# ------------------------------------------------------------------ windows, theme
head_ "the build-time chain"
genline="$(grep -rn 'go:generate.*rsrc' --include='*.go' "$REPO" 2>/dev/null | head -1)"
if [ -z "$genline" ]; then
    warn "no rsrc go:generate line: a Windows build of this app has no icon resource to load"
else
    gfile_abs="${genline%%:*}"; gdir="$(dirname "$gfile_abs")"; gdir_rel="${gdir#$REPO/}"
    gfile="$gdir_rel/$(basename "$gfile_abs")"
    ico="$(printf '%s' "$genline" | sed -n 's/.*-ico *\([^ ]*\).*/\1/p')"
    out="$(printf '%s' "$genline" | sed -n 's/.*-o *\([^ ]*\.syso\).*/\1/p')"
    if [ -n "$ico" ] && { [ -f "$gdir/$ico" ] || [ -f "$REPO/${ICONS:-.}/$(basename "$ico")" ]; }; then
        ok "$gfile reads $(basename "$ico")"
    else
        fail "$gfile reads $ico, which does not exist: run the generator"
    fi
    case "$out" in
        "") fail "$gfile names no .syso output" ;;
        *_windows_*)
            if [ -f "$gdir/$out" ]; then
                ok "committed $gdir_rel/$out"
                warn "its group icon must be numbered 1: cmd/gio/winres_test.go is what pins that"
            else
                fail "$out is named in go:generate but not committed: cd $gdir && go generate ./..."
            fi ;;
        *) fail "$out has no architecture in its name: a bare _windows.syso is linked into every Windows build" ;;
    esac
fi
if [ -n "$ICONS" ] && [ -d "$REPO/$ICONS/hicolor" ]; then
    n="$(find "$REPO/$ICONS/hicolor" -name '*.png' 2>/dev/null | wc -l)"
    s="$(find "$REPO/$ICONS/hicolor" -name '*.svg' 2>/dev/null | wc -l)"
    [ "$n" -gt 0 ] && ok "hicolor tree: $n rasters, $s scalable" || fail "hicolor tree is empty: regenerate"
    [ "$s" -gt 0 ] || fail "no scalable/apps SVG: a HiDPI launcher scales a 16 px raster into a 48 px tile"
    if [ -n "$GEN_ID" ]; then
        [ -f "$REPO/$ICONS/hicolor/scalable/apps/$GEN_ID.svg" ] \
            && ok "the theme holds $GEN_ID.svg" \
            || fail "hicolor/scalable/apps/$GEN_ID.svg missing: Icon=$GEN_ID resolves to nothing"
    fi
else
    [ -n "$ICONS" ] && warn "no hicolor tree under $ICONS: the desktop entry's Icon= resolves through it"
fi

printf '\n%s\n' "----------------------------------------"
if [ "$fails" = 0 ]; then
    echo "audit: pass ($warns warning(s))"
    exit 0
fi
echo "audit: $fails failure(s), $warns warning(s)"
exit 1
