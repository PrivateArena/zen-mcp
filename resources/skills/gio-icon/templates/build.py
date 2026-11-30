#!/usr/bin/env python3
"""Derive every icon artifact of a Gio app from one parametric description.

The mark is described once - the MARK tables, plus the layers function that reads
them - and everything else follows: the scalable SVG, the freedesktop hicolor theme
tree, the .ico, the .icns, and the rasters the binary embeds. Nothing else is ever
edited by hand.

    python3 build.py                    # svg, png, ico, icns, embed set
    python3 build.py --preview          # + a dark/light size contact sheet
    python3 build.py --only app         # one mark (a single-mark app)
    python3 build.py --out /tmp/icons   # write somewhere else (smoke test)

Requires rsvg-convert (librsvg2-bin); the rest is Python standard library. A
raster-derived mark (the cropping route) needs no extra dependency either: point a mark's "raster" key at a master PNG instead of describing paths.

Your mark goes in two places, and nowhere else: the tables between the MARK
markers, and the three functions under "layers" that turn those numbers into
[(fill, path, points)] triples. Everything else is machinery that has been run
against real panel sizes - fitting a mark to its own ink box, keeping tips exactly
on the curve, dropping stale sizes - and rewriting it buys nothing.
"""
import argparse
import base64
import glob
import math
import os
import shutil
import struct
import subprocess
import zlib

HERE = os.path.dirname(os.path.abspath(__file__))

# --------------------------------------------------------------- application id
# Must equal the id the app publishes (gioui.org/app.ID, the desktop entry file
# name, StartupWMClass). Filenames carry it, so the panel can find the icon.
APP_ID = "my-app"
APP_NAME = "My App"           # what <title> and the accessibility label say

# --------------------------------------------------------------------- colours
# Two tones of one hue: a light band over deeper primaries keeps the mark from
# going flat at 48 px and still merges into a single mass at 16 px. One flat
# colour loses its internal structure as soon as the size drops.
COVERT_FILL = "#f7bf43"
PRIMARY_FILL = "#e09a21"
SHIELD_FILL = "#184a90"

# ========================================================================== MARK
# ==========  YOUR MARK: THE TABLES BETWEEN THESE MARKERS, PLUS "layers" BELOW  ===
# The example mark is a feathered half wing: a covert band sweeping up to a point,
# with three primaries trailing off its underside, plus a shield for the brand
# variant. A "ribbon" is the outline of a quadratic curve whose half width follows
# a profile; the wing is one covert ribbon plus three primary ribbons.
#
# Canvas is 256 units on a side regardless of the size being rendered, so every
# number below is a fraction of the mark, never of a pixel size.
WING = {
    "covert": {
        "start": (24, 238),        # shoulder, cut square, tucked behind the shield
        "ctrl": (108, 100),        # bulges the leading edge outward
        "end": (230, 40),          # wing tip
        "width": 37,               # half width at the shoulder
        "taper": 1.5,              # half width = width * (1 - t**taper)
    },
    # Primaries, uppermost first: root on the covert, tip pointing down-right.
    "primaries": [
        {"start": (150, 116), "ctrl": (212, 120), "end": (252, 154), "width": 28},
        {"start": (124, 150), "ctrl": (192, 168), "end": (242, 210), "width": 30},
        {"start": (96, 188), "ctrl": (152, 212), "end": (200, 252), "width": 27},
    ],
    "primary_root": .22,           # fraction of the feather kept at full width
    "primary_bulge": 1.2,          # the root is thicker than the shaft
    "primary_taper": 2.0,
}

# The shield with the wing behind it: for the about screen, the tray, or anywhere
# the plain taskbar mark needs its frame of reference.
SHIELD = {
    "shield": {"cx": 100, "top": 112, "shy": 136, "hw": 68, "bot": 256},
    "wing": {"scale": 0.80, "shoulder": (112, 196), "root_cap": True},
}
# ======================================================================= END MARK

CANVAS = 256
# Transparent border around the ink bounding box, in canvas units. The mark is
# already fitted to its own box, so this is the only padding there is: 2 units is
# 0.125 px at 16 px, thinner than the antialiasing fringe, so the taskbar mark
# spends every pixel it can and keeps its own aspect ratio rather than padding.
# An emblem drawn inside the app wants an air gap, so it gets a wider margin.
MARGIN = 2                        # taskbar mark: greedy crop
BRAND_MARGIN = 8                  # in-app mark: needs air

# Every mark this app ships. "raster": "master.png" swaps the vector layers for a
# master PNG (the cropping route); the fit maths is the same either way.
MARKS = {
    "app": {
        "name": APP_ID,
        "theme": True,                       # desktop entry only resolves one icon
        "embed": [16, 24, 32, 48, 64, 128],  # what the window manager gets
        "margin": MARGIN,
        "raster": None,
    },
    "brand": {
        "name": APP_ID + "-brand",
        "theme": False,
        "embed": [32, 48, 64, 128, 256],     # what the app draws inside itself
        "margin": BRAND_MARGIN,
        "raster": None,
    },
}

# Sizes rendered into hicolor/; the freedesktop theme asks for a fixed ladder.
SIZES = [16, 24, 32, 48, 64, 128, 256, 512, 1024]

# ----------------------------------------------------------------- vector maths
def add(a, b): return (a[0] + b[0], a[1] + b[1])
def sub(a, b): return (a[0] - b[0], a[1] - b[1])
def mul(a, s): return (a[0] * s, a[1] * s)
def nrm(a):
    l = math.hypot(*a) or 1.0
    return (a[0] / l, a[1] / l)
def rot(a, deg):
    r = math.radians(deg)
    c, s = math.cos(r), math.sin(r)
    return (a[0] * c - a[1] * s, a[0] * s + a[1] * c)
def P(p): return "%.2f,%.2f" % p

def quad(a, c, b, t):
    m = 1 - t
    return (m * m * a[0] + 2 * m * t * c[0] + t * t * b[0],
            m * m * a[1] + 2 * m * t * c[1] + t * t * b[1])

def cubic(p0, p1, p2, p3, n=48):
    out = []
    for i in range(n + 1):
        t = i / n
        m = 1 - t
        out.append((m**3 * p0[0] + 3 * m * m * t * p1[0] + 3 * m * t * t * p2[0] + t**3 * p3[0],
                    m**3 * p0[1] + 3 * m * m * t * p1[1] + 3 * m * t * t * p2[1] + t**3 * p3[1]))
    return out

def poly(pts):
    return "M " + " L ".join(P(p) for p in pts) + " Z"

def ribbon(a, c, b, halfwidth, samples=140, root_cap=True, cap_pts=18):
    """Outline around the quadratic a-c-b with half width halfwidth(t), closed
    with a round cap at the start and a point at the end."""
    left, right = [], []
    for i in range(samples + 1):
        t = i / samples
        p = quad(a, c, b, t)
        tg = nrm(sub(quad(a, c, b, min(1.0, t + .001)), quad(a, c, b, max(0.0, t - .001))))
        w = halfwidth(t)
        nv = rot(tg, 90)
        left.append(add(p, mul(nv, w)))
        right.append(sub(p, mul(nv, w)))
    out = list(left) + list(reversed(right))
    if root_cap and halfwidth(0) > .5:
        tg = nrm(sub(quad(a, c, b, .001), a))
        nv = rot(tg, 90)
        w = halfwidth(0)
        cap = []
        for k in range(1, cap_pts):
            r = math.radians(180.0 * k / cap_pts)
            cap.append(add(sub(a, mul(tg, w * math.sin(r))), mul(nv, -w * math.cos(r))))
        out += cap
    return poly(out), out

def transform(pts, s, dx, dy):
    return [(p[0] * s + dx, p[1] * s + dy) for p in pts]

# ---------------------------------------------------------------------- layers
# The other half of a mark: read the tables above, return [(fill, path, points)] in
# painting order. The points are not decoration - they are the ink bounding box the
# whole canvas is fitted to, so a path that leaves them out ends up cropped by
# accident or padded by guesswork. Sample a curve, do not approximate it by hand:
# ribbon() and cubic() return their own samples for exactly this reason.

def wing_layers(scale=1.0, shoulder=None, root_cap=False):
    """[(fill, path, points)] painting order: primaries first, covert on top, so
    the plume always looks attached to the band it grows out of."""
    cv, w = WING["covert"], WING
    root, bulge, taper = w["primary_root"], w["primary_bulge"], w["primary_taper"]

    def primary_shape(f):
        hw = f["width"]
        def profile(t):
            if t < root:
                return hw * bulge
            return hw * (1 - ((t - root) / (1 - root)) ** taper)
        return ribbon(f["start"], f["ctrl"], f["end"], profile)

    paths, points = [], []
    for f in WING["primaries"]:
        d, pts = primary_shape(f)
        paths.append(d)
        points += pts
    covert, covert_pts = ribbon(cv["start"], cv["ctrl"], cv["end"],
                                lambda t: cv["width"] * (1 - t ** cv["taper"]), root_cap=root_cap)

    anchor = cv["start"]
    if shoulder is None:
        shoulder = anchor
    dx, dy = shoulder[0] - anchor[0] * scale, shoulder[1] - anchor[1] * scale
    return [
        (PRIMARY_FILL, " ".join(paths), transform(points, scale, dx, dy)),
        (COVERT_FILL, covert, transform(covert_pts, scale, dx, dy)),
    ]

def shield_layer(sh):
    """A classic shield: pointed crown, shoulders, tapering foot."""
    cx, top, shy, hw, bot = sh["cx"], sh["top"], sh["shy"], sh["hw"], sh["bot"]
    T, L, R, B = (cx, top), (cx - hw, shy), (cx + hw, shy), (cx, bot)
    segs = [
        ((cx - hw * .34, top + (shy - top) * .62), (cx - hw * .72, shy - (shy - top) * .05), L),
        ((cx - hw, shy + (bot - shy) * .52), (cx - hw * .58, bot - (bot - shy) * .08), B),
        ((cx + hw * .58, bot - (bot - shy) * .08), (cx + hw, shy + (bot - shy) * .52), R),
        ((cx + hw * .72, shy - (shy - top) * .05), (cx + hw * .34, top + (shy - top) * .62), T),
    ]
    d, pts, cur = "M %s " % P(T), [T], T
    for c1, c2, e in segs:
        piece = cubic(cur, c1, c2, e)
        pts += piece[1:]
        d += "C %s %s %s " % (P(c1), P(c2), P(e))
        cur = e
    return (SHIELD_FILL, d + "Z", pts)

def layers(mark):
    if mark == "app":
        return wing_layers()
    return wing_layers(scale=SHIELD["wing"]["scale"], shoulder=SHIELD["wing"]["shoulder"],
                       root_cap=SHIELD["wing"].get("root_cap", False)) \
        + [shield_layer(SHIELD["shield"])]

# ---------------------------------------------------------------------- framing
def fit(box, margin):
    """Uniform scale and translation that centred a box into the canvas, less a
    transparent margin. Aspect ratio is never broken: whatever slack is left goes
    to the short axis, so the mark's own shape decides the empty space."""
    x0, y0, x1, y1 = box
    side = CANVAS - 2 * margin
    s = min(side / (x1 - x0), side / (y1 - y0))
    tx = margin + (side - (x1 - x0) * s) / 2 - x0 * s
    ty = margin + (side - (y1 - y0) * s) / 2 - y0 * s
    return s, tx, ty

def master_path(cfg):
    """A raster master is written next to this script unless the path is absolute,
    and it is always a PNG: it is the only raster this script can measure (its ink
    box comes from the alpha channel) and the only one the pipeline re-encodes."""
    p = cfg["raster"]
    if not p.lower().endswith(".png"):
        raise SystemExit('raster master must be a PNG (crop-mark.py writes one): %s' % p)
    return p if os.path.isabs(p) else os.path.join(HERE, p)

def svg_of(mark, size=CANVAS):
    cfg = MARKS[mark]
    if cfg["raster"]:
        src = master_path(cfg)
        w, h, _ = png_size(src)
        box = raster_ink(src)
        s, tx, ty = fit(box, cfg["margin"])
        b64 = base64.b64encode(open(src, "rb").read()).decode()
        inner = ('    <image x="0" y="0" width="%d" height="%d" '
                 'href="data:image/png;base64,%s"/>' % (w, h, b64))
    else:
        ls = layers(mark)
        pts = [p for _, _, pp in ls for p in pp]
        xs = [p[0] for p in pts]
        ys = [p[1] for p in pts]
        s, tx, ty = fit((min(xs), min(ys), max(xs), max(ys)), cfg["margin"])
        inner = "\n".join('    <path fill="%s" fill-rule="nonzero" d="%s"/>' % (fill, path)
                          for fill, path, _ in ls)
    return ('<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 %d %d" width="%d" height="%d" '
            'role="img" aria-label="%s">\n'
            '  <title>%s</title>\n'
            '  <g transform="translate(%.3f %.3f) scale(%.5f)">\n%s\n  </g>\n</svg>\n'
            % (CANVAS, CANVAS, size, size, APP_NAME, APP_NAME, tx, ty, s, inner))

def render(svg_path, png_path, size):
    subprocess.run(["rsvg-convert", "-w", str(size), "-h", str(size), svg_path, "-o", png_path],
                   check=True)

# ---------------------------------------------------------------- binary formats
def png_size(data_or_path):
    """Width, height and colour type of a PNG, from the header alone."""
    data = data_or_path if isinstance(data_or_path, bytes) else open(data_or_path, "rb").read()
    w, h, _depth, ctype = struct.unpack(">IIBB", data[16:26])
    return w, h, ctype

def png_pixels(data):
    """Decode an 8 bit non interlaced RGB/RGBA PNG (what rsvg-convert writes)."""
    pos, idat, w, h, ctype = 8, [], 0, 0, 6
    while pos + 8 <= len(data):
        ln = struct.unpack(">I", data[pos:pos + 4])[0]
        typ = data[pos + 4:pos + 8]
        body = data[pos + 8:pos + 8 + ln]
        pos += 12 + ln
        if typ == b"IHDR":
            w, h, depth, ctype = struct.unpack(">IIBB", body[:10])
            if depth != 8 or ctype not in (2, 6):
                raise SystemExit("unexpected PNG format (depth %d, colour %d)" % (depth, ctype))
        elif typ == b"IDAT":
            idat.append(body)
        elif typ == b"IEND":
            break
    raw = zlib.decompress(b"".join(idat))
    bpp = 4 if ctype == 6 else 3
    stride = w * bpp
    prev = bytearray(stride)
    rows = []
    for y in range(h):
        off = y * (stride + 1)
        ft = raw[off]
        line = bytearray(raw[off + 1:off + 1 + stride])
        for x in range(stride):
            a = line[x - bpp] if x >= bpp else 0
            bb = prev[x]
            c = prev[x - bpp] if x >= bpp else 0
            if ft == 1:
                line[x] = (line[x] + a) & 0xFF
            elif ft == 2:
                line[x] = (line[x] + bb) & 0xFF
            elif ft == 3:
                line[x] = (line[x] + ((a + bb) >> 1)) & 0xFF
            elif ft == 4:
                p = a + bb - c
                pa, pb, pc = abs(p - a), abs(p - bb), abs(p - c)
                pred = a if (pa <= pb and pa <= pc) else (bb if pb <= pc else c)
                line[x] = (line[x] + pred) & 0xFF
        rows.append(line)
        prev = line
    return w, h, bpp, rows

def raster_ink(path):
    """Ink bounding box of a master PNG, in pixels: (x0, y0, x1, y1). A raster
    pasted from artwork is never centred by eye; the alpha channel says where it
    is, and a transparent border is cropped rather than scaled."""
    data = open(path, "rb").read()
    if png_size(data)[2] != 6:
        raise SystemExit("%s: a raster master needs an alpha channel (RGBA PNG)" % path)
    w, h, _, rows = png_pixels(data)
    x0, y0, x1, y1 = w, h, -1, -1
    for y, line in enumerate(rows):
        a = bytes(line[3::4])
        if not a.strip(b"\x00"):
            continue
        lo = len(a) - len(a.lstrip(b"\x00"))
        hi = len(a.rstrip(b"\x00")) - 1
        x0, y0, x1, y1 = min(x0, lo), min(y0, y), max(x1, hi), max(y1, y)
    if x1 < 0:
        raise SystemExit("%s: nothing but transparency" % path)
    return x0, y0, x1 + 1, y1 + 1

def write_png(path, w, h, rgba):
    raw = b"".join(b"\x00" + bytes(rgba[y * w * 4:(y + 1) * w * 4]) for y in range(h))
    def chunk(typ, data):
        c = typ + data
        return struct.pack(">I", len(data)) + c + struct.pack(">I", zlib.crc32(c) & 0xFFFFFFFF)
    with open(path, "wb") as fh:
        fh.write(b"\x89PNG\r\n\x1a\n")
        fh.write(chunk(b"IHDR", struct.pack(">IIBBBBB", w, h, 8, 6, 0, 0, 0)))
        fh.write(chunk(b"IDAT", zlib.compress(raw, 9)))
        fh.write(chunk(b"IEND", b""))

def upscale_nearest(src, dst, factor):
    """Pixel art blow-up, so the damage done by small sizes stays visible."""
    w, h, bpp, rows = png_pixels(open(src, "rb").read())
    big = bytearray(w * factor * h * factor * 4)
    for y in range(h * factor):
        line = rows[y // factor]
        for x in range(w * factor):
            o = (y * w * factor + x) * 4
            i = x // factor * bpp
            big[o:o + 4] = bytes(line[i:i + bpp]) if bpp == 4 else bytes((line[i], line[i + 1], line[i + 2], 255))
    write_png(dst, w * factor, h * factor, big)

def ico_bmp_entry(png_bytes):
    """32 bpp BGRA DIB: BITMAPINFOHEADER, bottom-up pixels, empty AND mask."""
    w, h, bpp, rows = png_pixels(png_bytes)
    px = bytearray()
    for line in reversed(rows):
        for x in range(w):
            i = x * bpp
            r, g, b = line[i], line[i + 1], line[i + 2]
            a = line[i + 3] if bpp == 4 else 255
            px += bytes((b, g, r, a))
    mask_row = (w + 31) // 32 * 4
    hdr = struct.pack("<IiiHHIIiiII", 40, w, h * 2, 1, 32, 0, len(px), 0, 0, 0, 0)
    return hdr + bytes(px) + bytes(mask_row * h)

def write_ico(pngs, path):
    """Every size in one .ico; 256 px stays a PNG payload, as Explorer expects."""
    entries = [(s, d if s >= 256 else ico_bmp_entry(d)) for s, d in sorted(pngs)]
    offset = 6 + 16 * len(entries)
    direntry, blobs = bytearray(), bytearray()
    for size, payload in entries:
        direntry += struct.pack("<BBBBHHII", size % 256, size % 256, 0, 0, 1, 32, len(payload), offset)
        offset += len(payload)
        blobs += payload
    with open(path, "wb") as fh:
        fh.write(struct.pack("<HHH", 0, 1, len(entries)) + bytes(direntry) + bytes(blobs))

ICNS_TYPES = {16: "icp4", 32: "icp5", 64: "ic12", 128: "ic07", 256: "ic08",
              512: "ic09", 1024: "ic14"}

# The ladders the two containers are expected to hold. A .ico without 256 px loses
# the large Explorer tile; an .icns without 512/1024 looks soft on a Retina Dock.
# Sizes with no ICNS chunk type (24, 48) go to the theme and the .ico only.
ICO_SIZES = [16, 24, 32, 48, 64, 128, 256]
ICNS_SIZES = [16, 32, 64, 128, 256, 512, 1024]

def write_icns(pngs, path):
    """ICNS of PNG payloads (Mac OS X 10.7 and later)."""
    chunks = b""
    for size, data in sorted(pngs):
        code = ICNS_TYPES.get(size)
        if code:
            chunks += code.encode() + struct.pack(">I", len(data) + 8) + data
    with open(path, "wb") as fh:
        fh.write(b"icns" + struct.pack(">I", len(chunks) + 8) + chunks)

# ----------------------------------------------------------------------- preview
def write_preview(svg, out_png, sizes=(16, 24, 32, 48, 64, 128), zoom=5):
    """Each size blown up pixel-perfect and shown at 1:1, on a dark and a light
    panel colour: the two things a taskbar can look like."""
    tiles = os.path.join(os.path.dirname(out_png) or ".", ".preview-tiles")
    os.makedirs(tiles, exist_ok=True)
    cells = []
    for s in sizes:
        small = os.path.join(tiles, "t%d.png" % s)
        render(svg, small, s)
        big = os.path.join(tiles, "z%d.png" % s)
        upscale_nearest(small, big, zoom)
        cells.append((s, os.path.abspath(big), os.path.abspath(small), max(s * zoom, 96)))

    pad = 16
    row_h = max(s * zoom for s, _, _, _ in cells) + 16 + 128
    width = pad + sum(c[3] + pad for c in cells)
    height = row_h * 2 + pad * 3
    body = []
    rows = [(pad, "#2b2f36"), (pad * 2 + row_h, "#e8eaee")]
    for y0, bg in rows:
        body.append('<rect x="0" y="%d" width="%d" height="%d" fill="%s"/>'
                    % (y0 - pad, width, row_h + pad, bg))
    x = pad
    for s, big, small, cw in cells:
        for y0, _ in rows:
            body.append('<image x="%.1f" y="%.1f" href="file://%s"/>' % (x + (cw - s * zoom) / 2, y0, big))
            body.append('<image x="%.1f" y="%.1f" href="file://%s"/>'
                        % (x + (cw - s) / 2, y0 + max(c[0] for c in cells) * zoom + 16, small))
        x += cw + pad
    sheet = ('<svg xmlns="http://www.w3.org/2000/svg" xmlns:xlink="http://www.w3.org/1999/xlink" '
             'width="%d" height="%d" viewBox="0 0 %d %d">%s</svg>'
             % (width, height, width, height, "".join(body)))
    tmp = out_png + ".svg"
    with open(tmp, "w") as fh:
        fh.write(sheet)
    subprocess.run(["rsvg-convert", "-w", str(width), "-h", str(height), tmp, "-o", out_png], check=True)
    os.remove(tmp)
    shutil.rmtree(tiles, ignore_errors=True)

# ------------------------------------------------------------------------- emit
def sweep(mark, name, out):
    """Delete what this script previously wrote for a mark, so a change of size
    list or name cannot leave a stale file behind."""
    theme = os.path.join(out, "hicolor")
    sizes = [os.path.join(theme, d, "apps", name + ".png") for d in os.listdir(theme)] if os.path.isdir(theme) else []
    stale = [os.path.join(out, name + ext) for ext in (".svg", ".ico", ".icns")] \
        + sizes + [os.path.join(theme, "scalable", "apps", name + ".svg"),
                   os.path.join(out, "preview-%s.png" % mark)] \
        + glob.glob(os.path.join(out, "appicon", "%s-*.png" % mark))
    for path in stale:
        if os.path.isfile(path):
            os.remove(path)

def check(out, wanted):
    """Fail loudly if anything on disk disagrees with the tables above. The
    embedded set is compiled into a binary, so a stale raster is invisible."""
    want = {"%s-%d.png" % (m, s) for m in wanted for s in wanted[m]["embed"]}
    embed_dir = os.path.join(out, "appicon")
    if not os.path.isdir(embed_dir):
        raise SystemExit("icons: %s does not exist, so nothing was written" % embed_dir)
    every = {f for f in os.listdir(embed_dir) if f.endswith(".png")}
    have = {f for f in every if f.split("-")[0] in wanted}
    if have != want:
        missing, extra = sorted(want - have), sorted(have - want)
        raise SystemExit("icons: appicon/ disagrees with the embed table\n  missing %s\n  extra   %s"
                         % (", ".join(missing) or "-", ", ".join(extra) or "-"))
    # Rasters of a mark this run did not emit are not checked, so say so: the
    # binary embeds whatever is on disk, not what one run happened to write.
    strangers = sorted(f for f in every - have if f.split("-")[0] in MARKS)
    if strangers:
        print("note   %d raster(s) of marks not emitted in this run: %s"
              % (len(strangers), ", ".join(strangers[:6])))
    unknown = sorted(f for f in every - have if f.split("-")[0] not in MARKS)
    if unknown:
        raise SystemExit("icons: appicon/ holds files no mark owns: %s"
                         % ", ".join(unknown))
    for mark, cfg in wanted.items():
        if not cfg["theme"]:
            continue
        rasters = glob.glob(os.path.join(out, "hicolor", "*", "apps", cfg["name"] + ".png"))
        if rasters and {os.path.basename(p) for p in rasters} - {cfg["name"] + ".png"}:
            raise SystemExit("icons: hicolor/ holds a mark other than %s.png" % cfg["name"])
        scalable = os.path.join(out, "hicolor", "scalable", "apps", cfg["name"] + ".svg")
        if not os.path.isfile(scalable):
            raise SystemExit("icons: %s is missing" % scalable)
    print("check  %d embedded rasters match the table; theme tree and scalable svg present"
          % len(have))

def emit(mark, out, sizes):
    """Write <name>.svg plus, for the themed mark, the desktop theme tree and the
    executable containers. Every mark also gets the rasters the binary embeds."""
    cfg = MARKS[mark]
    name, theme = cfg["name"], cfg["theme"]
    if not os.path.isdir(os.path.join(out, "hicolor")):
        os.makedirs(os.path.join(out, "hicolor"))
    sweep(mark, name, out)

    svg_path = os.path.join(out, name + ".svg")
    with open(svg_path, "w") as fh:
        fh.write(svg_of(mark))
    print("svg    %s" % svg_path)

    if theme:
        for s in sizes:
            d = os.path.join(out, "hicolor", "%dx%d" % (s, s), "apps")
            os.makedirs(d, exist_ok=True)
            render(svg_path, os.path.join(d, name + ".png"), s)
        scalable = os.path.join(out, "hicolor", "scalable", "apps")
        os.makedirs(scalable, exist_ok=True)
        shutil.copyfile(svg_path, os.path.join(scalable, name + ".svg"))
        print("png    %d sizes in hicolor/ (+ scalable)" % len(sizes))
        # The containers want their own ladders. --sizes shrinks the *theme* tree;
        # letting it shrink these too would quietly cost Explorer its large tile and
        # the Dock its Retina chunk, which is a packaging bug, not a theme choice.
        pngs = []
        for s in sorted(set(ICO_SIZES) | set(ICNS_SIZES)):
            p = os.path.join(out, "hicolor", "%dx%d" % (s, s), "apps", name + ".png")
            if not os.path.isfile(p):
                p = os.path.join(out, ".%s-%d.png" % (name, s))   # container only
                render(svg_path, p, s)
            pngs.append((s, open(p, "rb").read()))
            if os.path.basename(p).startswith("."):
                os.remove(p)
        write_ico([e for e in pngs if e[0] <= 256], os.path.join(out, name + ".ico"))
        write_icns([e for e in pngs if e[0] in ICNS_TYPES], os.path.join(out, name + ".icns"))
        print("ico    %s\nicns   %s" % (os.path.join(out, name + ".ico"),
                                        os.path.join(out, name + ".icns")))

    embed_dir = os.path.join(out, "appicon")
    os.makedirs(embed_dir, exist_ok=True)
    for s in cfg["embed"]:
        render(svg_path, os.path.join(embed_dir, "%s-%d.png" % (mark, s)), s)
    print("embed  %s (%s)" % (embed_dir, ", ".join(str(s) for s in cfg["embed"])))

def main():
    ap = argparse.ArgumentParser(description=__doc__,
                                 formatter_class=argparse.RawDescriptionHelpFormatter)
    ap.add_argument("--out", default=HERE, help="where to write the assets (default: this directory)")
    ap.add_argument("--sizes", default=",".join(str(s) for s in SIZES),
                    help="sizes to render into hicolor/ (the .ico and .icns keep their own ladders)")
    ap.add_argument("--only", action="append", help="emit one mark (repeatable); default: all")
    ap.add_argument("--preview", action="store_true", help="also write the contact sheets")
    args = ap.parse_args()
    sizes = [int(x) for x in args.sizes.split(",") if x]

    wanted = {m: c for m, c in MARKS.items() if not args.only or m in args.only}
    unknown = set(args.only or []) - set(MARKS)
    if unknown:
        raise SystemExit("unknown mark: %s (have %s)" % (", ".join(sorted(unknown)), ", ".join(MARKS)))

    for mark in wanted:
        emit(mark, args.out, sizes)
    check(args.out, wanted)

    if args.preview:
        for mark in wanted:
            out = os.path.join(args.out, "preview-%s.png" % mark)
            write_preview(os.path.join(args.out, MARKS[mark]["name"] + ".svg"), out)
            print("prev   %s" % out)

if __name__ == "__main__":
    main()
