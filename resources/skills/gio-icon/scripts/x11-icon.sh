#!/usr/bin/env bash
#
# Read the icon back out of the window manager: the only proof that the bridge
# actually published anything.
#
#   x11-icon.sh zen-valkyrie                       # by WM_CLASS
#   x11-icon.sh --id 0x1234567                     # by id
#   x11-icon.sh my-app --expect 16,24,32,48,64,128 # assert the size set
#   x11-icon.sh my-app --expect appicon            # sizes from <dir>/app-*.png
#   x11-icon.sh my-app --wait 10                   # poll for the window
#
# _NET_WM_ICON carries one header per image (width, height) followed by its
# pixels, so a panel picks the size it wants instead of scaling one. xprop
# understands the layout and prints a heading per card, which is what this script
# counts; a missing property, an empty list, or a single oversized card are the
# three ways the write goes wrong without any error anywhere.
set -euo pipefail

ID=""
CLASS=""
EXPECT=""
WAIT=0

while [ $# -gt 0 ]; do
    case "$1" in
        --id)     ID="$2"; shift 2 ;;
        --expect) EXPECT="$2"; shift 2 ;;
        --wait)   WAIT="$2"; shift 2 ;;
        -h|--help) sed -n '2,16p' "$0"; exit 0 ;;
        -*)       echo "unknown option: $1" >&2; exit 2 ;;
        *)        CLASS="$1"; shift ;;
    esac
done

if [ -z "$ID" ]; then
    [ -n "$CLASS" ] || { echo "usage: x11-icon.sh <wmclass> | --id <id>" >&2; exit 2; }
    command -v xdotool >/dev/null || { echo "xdotool not found; pass --id" >&2; exit 1; }
    end=$((SECONDS + WAIT + 1))
    while :; do
        ID="$(xdotool search --class "$CLASS" 2>/dev/null | tail -1 || true)"
        [ -n "$ID" ] && break
        [ "$SECONDS" -lt "$end" ] || { echo "no X11 window with class $CLASS" >&2; exit 1; }
        sleep 0.5
    done
fi

command -v xprop >/dev/null || { echo "xprop not found" >&2; exit 1; }
[ -n "$CLASS" ] || CLASS="$(xprop -id "$ID" -notype WM_CLASS 2>/dev/null | sed 's/.*"\(.*\)".*/\1/' || true)"

raw="$(xprop -id "$ID" _NET_WM_ICON 2>/dev/null || true)"
if [ -z "$raw" ]; then
    echo "window $ID ($CLASS): _NET_WM_ICON is not set - the panel falls back to a placeholder" >&2
    exit 1
fi

cards="$(printf '%s\n' "$raw" | grep -o 'Icon ([0-9]* x [0-9]*)' \
         | sed 's/[^0-9x]*\([0-9]*\) x \([0-9]*\).*/\1/' | sort -n | uniq | tr '\n' ',' | sed 's/,$//')"

if [ -z "$cards" ]; then
    echo "window $ID ($CLASS): the property exists but holds no readable card header" >&2
    exit 1
fi

# --expect takes a size list (16,24,...) or a directory of <mark>-<size>.png,
# optionally qualified as <dir>:<mark>. Given a bare directory, the mark owning the
# smallest raster is used - the taskbar mark, the only one the WM is given.
if [ -n "$EXPECT" ]; then
    case "$EXPECT" in
        *[!0-9,]*)
            # Not a size list, so a path. A path that does not exist is a typo, and
            # saying so beats comparing against an expectation made of its words.
            dir="${EXPECT%%:*}"
            mark="${EXPECT##*:}"
            [ "$mark" = "$EXPECT" ] && mark=""
            [ -d "$dir" ] || { echo "no such directory to read sizes from: $dir (a size list looks like 16,24,32)" >&2; exit 2; }
            if [ -z "$mark" ]; then
                best=""; bestmin=""
                for f in "$dir"/*-*.png; do
                    [ -e "$f" ] || continue
                    b="$(basename "$f")"; s="${b##*-}"; s="${s%.png}"
                    case "$s" in ''|*[!0-9]*) continue ;; esac
                    if [ -z "$bestmin" ] || [ "$s" -lt "$bestmin" ]; then bestmin="$s"; best="${b%-*}"; fi
                done
                mark="$best"
                [ -n "$mark" ] || { echo "$dir holds no <mark>-<size>.png rasters; pass <dir>:<mark>" >&2; exit 2; }
            fi
            want="$(ls "$dir/$mark"-*.png 2>/dev/null | sed 's/.*-\([0-9]*\)\.png/\1/' \
                  | sort -n | uniq | tr '\n' ',' | sed 's/,$//')"
            echo "expecting the '$mark' mark from $dir" >&2
            ;;
        *)
            want="$(printf '%s' "$EXPECT" | tr ',' '\n' | tr -d ' ' | sort -n | uniq | tr '\n' ',' | sed 's/,$//')"
            ;;
    esac
    if [ "$want" != "$cards" ]; then
        echo "window $ID ($CLASS): published [$cards], expected [$want]" >&2
        echo "  a missing size costs the panel a scaled guess; rerun the icon build script and rebuild" >&2
        exit 1
    fi
fi

echo "window $ID ($CLASS): _NET_WM_ICON published at $cards px"
