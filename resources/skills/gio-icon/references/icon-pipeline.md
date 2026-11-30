# The generator: one description, every artifact

`templates/build.py` is the whole asset pipeline in one file with no dependencies
beyond `rsvg-convert` and the Python standard library. It exists so that no output
is ever edited by hand: the mark is numbers, and every format is derived from them
in one pass.

## Run it

```sh
python3 assets/icons/build.py                 # everything, in place
python3 assets/icons/build.py --preview       # + preview-<mark>.png per mark
python3 assets/icons/build.py --only app      # one mark (single-mark app)
python3 assets/icons/build.py --out /tmp/x    # throwaway render, to judge a change
python3 assets/icons/build.py --sizes 16,32,128   # shrink the theme ladder
```

`--out` to a scratch directory is the cheap review loop: same report, nothing the
repository cares about written. `--sizes` shrinks the *theme* tree only; the `.ico`
and `.icns` always get their own ladders (`ICO_SIZES`, `ICNS_SIZES`), because a
packaging container missing 256 px is a bug and not a style choice.

Every sheet writes `preview-<mark>.png` beside the artifacts and `sweep()` deletes it
with the mark's other outputs, so a sheet on disk is always this mark, now.

## What it writes

| Output | From | Read by |
| :-- | :-- | :-- |
| `<id>.svg` | the mark | the theme's scalable slot, and the base of every raster |
| `hicolor/<S>x<S>/apps/<id>.png` | `<id>.svg` at S px | the desktop entry's `Icon=` |
| `hicolor/scalable/apps/<id>.svg` | copy | HiDPI launchers |
| `<id>.ico` (≤256) | the same PNGs | `rsrc` → the Windows `.syso` |
| `<id>.icns` (16…1024, one chunk per code) | the same PNGs | `CFBundleIconFile` in the macOS bundle |
| `appicon/<mark>-<S>.png` | the mark at S px | `//go:embed` → `wmicon`, the about screen |

The PNGs, `.ico` and `.icns` are all derived from the same rendered ladder, which
is why the Windows and Linux icons can never disagree: they are the same pixels.

## What you are allowed to edit

The tables above and between the `MARK` banners (`APP_ID`, the colours,
`MARGIN`/`BRAND_MARGIN`, `SIZES`, `MARKS`) and the `layers` functions - the two
places a mark actually lives.

```python
MARKS = {
    "app":   {"name": APP_ID, "theme": True,  "embed": [16,24,32,48,64,128],
              "margin": MARGIN, "raster": None},
    "brand": {"name": APP_ID + "-brand", "theme": False,
              "embed": [32,48,64,128,256], "margin": BRAND_MARGIN, "raster": None},
}
```

- `theme: True` on exactly one mark: the desktop entry resolves one icon name, and
  the `.ico`/`.icns` are named after it.
- `embed` lists what the binary carries. That table, `appicon.go`'s glob and the
  pinned test in `appicon_test.go` have to agree, and each one states the same list
  independently, so a rename or a shrunk ladder fails somewhere instead of shipping.
- `"raster": "master.png"` switches that mark from geometry to artwork. The master
  is measured from its alpha channel and fitted exactly like a vector mark, so the
  cropping route needs no other change to the pipeline.

Everything else is machinery: the quadratic/cubic maths, the ink-box fit, the
PNG/ICO/ICNS writers, the theme sweep, the contact sheet. It is the part that was
hard, and the part that does not need to be re-derived. One rule inside it is worth
knowing even when never touched: `layers()` returns `(fill, path, points)`, and the
points are the ink box the canvas is fitted to - a path whose samples are left out
is framed by accident.

## Fitting, in one function

```python
def fit(box, margin):
    side = CANVAS - 2 * margin
    s = min(side / (x1 - x0), side / (y1 - y0))       # uniform: never distorted
    tx = margin + (side - (x1 - x0) * s) / 2 - x0 * s  # centred on the ink, not the canvas
```

The box is the *ink* box of the geometry (or of the alpha channel), so the mark
fills the tile whatever its authoring coordinates were, and the leftover on the
short axis is the mark's own aspect ratio.

## Staleness is the failure mode

`//go:embed` freezes the rasters at build time. A regenerated mark whose PNGs were
not rebuilt, or a mark whose geometry changed while the PNGs kept their mtime, both
produce a binary that ships the old icon and reports nothing. Three defences, all
mechanical:

1. `sweep()` deletes the mark's old outputs before writing, so a changed size list
   or a renamed mark cannot leave a stale file behind.
2. `check()` compares the *names* in `appicon/` against the embed table for the
   marks this run emitted, fails on a file no mark owns, and notes rasters left over
   from a mark it did not emit — names only, never content.
3. `scripts/audit.sh` re-runs the generator into a scratch directory and compares
   the bytes, which is the only staleness test that survives a `git clone` (a clone
   stamps every file with the same second, so mtimes say nothing).

## rsvg-convert, the two limits that bite

**1. An `<image>` may not resolve outside the SVG's own directory tree.** Measured on
rsvg-convert 2.63.4 / librsvg 2.63, with a red PNG and a 256-box SVG, scoring the
output pixels:

| href in the SVG | resolved | drawn? |
| :-- | :-- | :-- |
| `red.png` | same directory | yes |
| `sub/red.png` | subdirectory | yes |
| `../mtx_other/red.png` | parent, outside | **no** |
| `file:///abs/same/dir/red.png` | same directory, absolute | yes |
| `file:///abs/elsewhere/red.png` | outside, absolute | **no** |
| `data:image/png;base64,…` | in the file | yes |

No warning, no error, no non-zero exit: the image is missing from the result. So
*every candidate SVG must be self-contained* — paths, or a base64 `data:` URI, which
is exactly what `build.py` and `crop-mark.py` emit for a raster mark. And a sheet
builder must live in the directory of the things it draws, which is why `contact.py`
writes `.contact-tiles/` next to its output and puts the sheet SVG in there. If you
compose a sheet anywhere else, you get a sheet of empty panels and a clean exit code.

**2. Size comes from the command line, not from the ladder.** `render()` always
passes `-w` and `-h`. Pass neither and the SVG renders at its own intrinsic 256, so a
"ladder" of six sizes is silently six copies of one file; pass only `-w` and the
height follows the aspect ratio, which for a square mark is the same thing.

If `rsvg-convert` is missing, every script that renders fails at the first call with a
`FileNotFoundError` — check for the binary before starting a design pass, not in the
middle of one:

```sh
command -v rsvg-convert || echo "install librsvg2-bin (apt) / librsvg (brew)"
```

## Why the ICO and ICNS are written here

Both containers are trivially small formats, and the standard tools for them pull
in an image library or a desktop framework (`png2ico`, `iconutil`, ImageMagick).
Writing them from `struct` costs about forty lines on top of the PNG decoder they
share with the preview, needs nothing installed, and
means the same script runs on a CI box and on a machine where the packaging tools
are the wrong version. The two containers cost about forty lines; the PNG decoder
they lean on is the rest, and it is shared with the pixel-perfect preview. The `.ico` carries 32 bpp BGRA DIBs below 256 px and a PNG
payload at 256, which is what Explorer expects; the `.icns` uses the PNG chunk
types (`icp4`…`ic14`), which is what macOS 10.7+ reads.
