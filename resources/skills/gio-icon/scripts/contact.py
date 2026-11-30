#!/usr/bin/env python3
"""Compose candidate marks into ONE contact sheet, at real panel sizes.

    contact.py --out /tmp/sheet.png a.svg b.svg c.png
    contact.py --sizes 16,24,32,48 --bg dark /tmp/icons/appicon/app-*.png
    contact.py --out sheet.png --label idea-*.svg

Rows are sizes (rendered for real, then blown up pixel-perfect so the damage a
small size does stays visible); columns are candidates; within a row, the dark
and light panel backgrounds sit side by side. One sheet, one look: N marks cost
one image instead of N, whether the eyes are the agent's own or a vision
subagent's. Inputs may be SVG (rendered through rsvg-convert) or PNG.

Tiles are written to .contact-tiles next to --out, and the sheet is written inside
that directory: rsvg-convert resolves an <image> href only within the directory tree
of the SVG being converted, and silently skips anything else - no warning, no error
exit. A candidate SVG that references its own images has to keep them beside itself
for the same reason.
"""
import argparse
import base64
import importlib.util
import os
import shutil
import subprocess
import sys

# Importing templates/build.py for its PNG and SVG helpers must not leave a
# __pycache__ beside a checked-in template.
sys.dont_write_bytecode = True

HERE = os.path.dirname(os.path.abspath(__file__))
BUILD = os.path.abspath(os.path.join(HERE, os.pardir, "templates", "build.py"))

spec = importlib.util.spec_from_file_location("iconbuild", BUILD)
iconbuild = importlib.util.module_from_spec(spec)
spec.loader.exec_module(iconbuild)

PANELS = {"dark": "#2b2f36", "light": "#e8eaee"}
GAP = 8


def wrap_raster(path, work):
    """Wrap a PNG in the 256 unit box, ink-fitted, so a cropped candidate is
    judged on the same footing as a drawn one."""
    data = open(path, "rb").read()
    w, h, ctype = iconbuild.png_size(data)
    box = iconbuild.raster_ink(path) if ctype == 6 else (0, 0, w, h)
    s, tx, ty = iconbuild.fit(box, iconbuild.MARGIN)
    svg = ('<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 256 256" width="256" height="256">'
           '<g transform="translate(%.3f %.3f) scale(%.5f)">'
           '<image x="0" y="0" width="%d" height="%d" href="data:image/png;base64,%s"/></g></svg>'
           % (tx, ty, s, w, h, base64.b64encode(data).decode()))
    tmp = os.path.join(work, os.path.basename(path) + ".svg")
    with open(tmp, "w") as fh:
        fh.write(svg)
    return tmp


def size_one(src, size, out_png, work):
    """One candidate at one pixel size, whatever the input was. A raster input
    is wrapped in an SVG inside the tile directory: rsvg reads images that live
    beside the sheet, not just anywhere on disk."""
    low = src.lower()
    if low.endswith(".svg"):
        iconbuild.render(src, out_png, size)
    elif low.endswith(".png"):
        iconbuild.render(wrap_raster(src, work), out_png, size)
    else:
        # jpeg/webp have no alpha the pipeline could trust a crop from, and the
        # only decoder here is the PNG one in build.py.
        raise SystemExit("%s: only .svg and .png are candidates; make a master first: "
                         "crop-mark.py %s --out master.png" % (src, src))


def main():
    ap = argparse.ArgumentParser(description=__doc__,
                                 formatter_class=argparse.RawDescriptionHelpFormatter)
    ap.add_argument("inputs", nargs="+", help="SVG or PNG candidates")
    ap.add_argument("--out", default="contact-sheet.png")
    ap.add_argument("--sizes", default="16,24,32,48,64,128")
    ap.add_argument("--bg", default="dark,light", help="comma list of %s" % ", ".join(PANELS))
    ap.add_argument("--cell", type=int, default=128, help="box a size is scaled up into")
    ap.add_argument("--label", action="store_true", help="file name above each column")
    args = ap.parse_args()

    sizes = [int(x) for x in args.sizes.split(",") if x.strip()]
    bgs = [b.strip() for b in args.bg.split(",") if b.strip()]
    for b in bgs:
        if b not in PANELS:
            raise SystemExit("unknown --bg %r (have %s)" % (b, ", ".join(PANELS)))

    out_abs = os.path.abspath(args.out)
    work = os.path.join(os.path.dirname(out_abs) or ".", ".contact-tiles")
    os.makedirs(work, exist_ok=True)
    sheet_svg = None
    try:
        cols = []
        for i, src in enumerate(args.inputs):
            src = os.path.abspath(src)
            if not os.path.isfile(src):
                raise SystemExit("no such file: %s" % src)
            cells = []
            for s in sizes:
                small = os.path.join(work, "c%d-%d.png" % (i, s))
                size_one(src, s, small, work)
                factor = max(1, args.cell // s)
                big = os.path.join(work, "c%d-%d-z.png" % (i, s))
                iconbuild.upscale_nearest(small, big, factor)
                w, h, _ = iconbuild.png_size(open(big, "rb").read())
                cells.append((w, h, big))
            cols.append((os.path.basename(src), cells))

        maxw = max(w for _, cells in cols for w, _, _ in cells)
        row_h = [max(cells[n][1] for _, cells in cols) for n in range(len(sizes))]
        col_w = len(bgs) * maxw + (len(bgs) - 1) * GAP
        pad, label_h, gut = 12, (22 if args.label else 0), 34
        width = gut + pad + len(cols) * (col_w + pad)
        body, y = [], pad + label_h
        for n, size in enumerate(sizes):
            body.append('<text x="4" y="%.1f" font-size="12" fill="#999">%d</text>' % (y + 12, size))
            x = gut + pad
            for name, cells in cols:
                w, h, path = cells[n]
                for bi, bg in enumerate(bgs):
                    bx = x + bi * (maxw + GAP)
                    body.append('<rect x="%.1f" y="%.1f" width="%d" height="%d" fill="%s"/>'
                                % (bx, y, maxw, h, PANELS[bg]))
                    body.append('<image x="%.1f" y="%.1f" width="%d" height="%d" href="file://%s"/>'
                                % (bx + (maxw - w) / 2, y, w, h, path))
                if args.label and n == 0:
                    body.append('<text x="%.1f" y="%.1f" font-size="14" fill="#777">%s</text>'
                                % (x, pad - 4, name[:30]))
                x += col_w + pad
            y += row_h[n] + pad
        height = y + pad

        # The sheet is written among its tiles: rsvg only loads images that sit
        # next to the SVG it is converting.
        sheet_svg = os.path.join(work, "sheet.svg")
        with open(sheet_svg, "w") as fh:
            fh.write('<svg xmlns="http://www.w3.org/2000/svg" width="%d" height="%d" '
                     'viewBox="0 0 %d %d">%s</svg>' % (width, height, width, height, "".join(body)))
        subprocess.run(["rsvg-convert", "-w", str(width), "-h", str(height),
                        sheet_svg, "-o", out_abs], check=True)
        print(out_abs)
    finally:
        if sheet_svg and os.path.exists(sheet_svg):
            os.remove(sheet_svg)
        if os.environ.get("CONTACT_KEEP"):
            print("tiles kept in", work, file=sys.stderr)
        else:
            shutil.rmtree(work, ignore_errors=True)


if __name__ == "__main__":
    main()
