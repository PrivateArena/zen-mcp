#!/usr/bin/env python3
"""Turn existing artwork into a master PNG for the cropping route.

    crop-mark.py logo.png --out master.png          # trim, knock out the paper, fit
    crop-mark.py sheet.png --box 640,128,896,384 --out master.png   # one cell
    crop-mark.py mark.jpg --knockout '#ffffff' --tolerance 40 --out master.png
    crop-mark.py app-store-512.png --pad 6 --size 1024 --out master.png

Any format Pillow can read is an acceptable input; the output is always RGBA PNG,
because that is the only raster the pipeline can measure (the ink box comes from
the alpha channel) and re-encode.

The result is one RGBA master, ink cropped, uniformly scaled into a square canvas
of --size (1024 by default), ready for build.py:

    MARKS = {"app": {..., "raster": "master.png"}, ...}

Nothing here redraws the mark: the crop keeps the artwork's own shape, and the
pipeline does the same ink-fit maths it does for vector marks, so the master's
padding is irrelevant to the final crop. Requires Pillow (the one dependency of
this route); the vector route needs none.
"""
import argparse
import os
import sys

try:
    from PIL import Image
except ImportError:
    sys.exit("crop-mark.py needs Pillow: python3 -m pip install pillow")


def hex_rgb(value):
    v = value.strip().lstrip("#")
    if len(v) == 3:
        v = "".join(c * 2 for c in v)
    if len(v) != 6:
        raise argparse.ArgumentTypeError("not a colour: %r (use #rrggbb)" % value)
    return tuple(int(v[i:i + 2], 16) for i in (0, 2, 4))


def main():
    ap = argparse.ArgumentParser(description=__doc__,
                                 formatter_class=argparse.RawDescriptionHelpFormatter)
    ap.add_argument("source", help="existing artwork: png, jpeg, webp... anything Pillow reads")
    ap.add_argument("--out", default="master.png")
    ap.add_argument("--size", type=int, default=1024, help="master edge in pixels")
    ap.add_argument("--pad", type=float, default=0.0,
                    help="keep this percent of the box as transparent border")
    ap.add_argument("--knockout", type=hex_rgb, default=None,
                    help="make pixels near this colour transparent (artwork on paper)")
    ap.add_argument("--tolerance", type=int, default=24, help="channel distance for --knockout")
    ap.add_argument("--no-trim", action="store_true", help="keep the source's own margins")
    ap.add_argument("--box", default=None,
                    help="crop to x0,y0,x1,y1 in source pixels first (a region of a sheet)")
    ap.add_argument("--alpha-cut", type=int, default=0, metavar="A",
                    help="crush alpha below A to opaque-free: a hard edge survives 16 px "
                         "better than a soft one (try 40)")
    args = ap.parse_args()

    if not os.path.isfile(args.source):
        sys.exit("no such file: %s" % args.source)

    im = Image.open(args.source).convert("RGBA")
    if args.box:
        try:
            box = tuple(int(v) for v in args.box.replace(" ", ",").split(","))
        except ValueError:
            sys.exit("--box wants x0,y0,x1,y1 in pixels, got %r" % args.box)
        if len(box) != 4 or box[2] <= box[0] or box[3] <= box[1]:
            sys.exit("--box %r: x1 must exceed x0 and y1 must exceed y1" % (args.box,))
        im = im.crop(box)
    w, h = im.size
    removed = 0
    if args.knockout:
        px = im.load()
        kr, kg, kb = args.knockout
        tol = max(0, args.tolerance)
        for y in range(h):
            for x in range(w):
                r, g, b, a = px[x, y]
                if abs(r - kr) <= tol and abs(g - kg) <= tol and abs(b - kb) <= tol:
                    px[x, y] = (r, g, b, 0)
                    removed += 1
    if args.alpha_cut:
        cut = args.alpha_cut
        px = im.load()
        for y in range(h):
            for x in range(w):
                r, g, b, a = px[x, y]
                if a < cut:
                    px[x, y] = (r, g, b, 0)

    if args.no_trim:
        box = (0, 0, w, h)
    else:
        # Ask the alpha channel where the ink is. The colour channels of a
        # knocked-out pixel still hold the paper colour, so getbbox() on the
        # composited image would find the whole frame.
        box = im.split()[3].getbbox()
    if not box:
        sys.exit("%s: nothing but transparency after the crop" % args.source)
    im = im.crop(box)
    iw, ih = im.size

    # Uniform scale only: a mark that is stretched to a square is a different mark.
    side = int(args.size * (1.0 - min(0.9, max(0.0, args.pad / 100.0))))
    s = min(side / iw, side / ih)
    nw, nh = max(1, round(iw * s)), max(1, round(ih * s))
    im = im.resize((nw, nh), Image.LANCZOS)

    canvas = Image.new("RGBA", (args.size, args.size), (0, 0, 0, 0))
    canvas.paste(im, ((args.size - nw) // 2, (args.size - nh) // 2), im)
    out = os.path.abspath(args.out)
    canvas.save(out)

    print(out)
    print("source %dx%d ink %dx%d -> master %dx%d ink %dx%d" % (w, h, iw, ih,
                                                                 args.size, args.size, nw, nh))
    if removed:
        print("knocked out %d paper pixels (%.1f%% of the source)"
              % (removed, 100.0 * removed / (w * h)))


if __name__ == "__main__":
    main()
