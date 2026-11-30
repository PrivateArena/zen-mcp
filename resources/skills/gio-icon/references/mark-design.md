# Designing a mark that survives 16 px

A taskbar icon is the smallest piece of a brand most users ever see. Everything
below is about one constraint: the mark has to still be *that thing* at 16 px, on
someone else's background, next to twelve other icons.

## What the size ladder actually does to a mark

| Size | Where | What survives |
| :-- | :-- | :-- |
| 16 | panel button, small title bar | silhouette and mass; internal structure is gone |
| 24 | compact panels, tray | silhouette; two tones begin to separate |
| 32–48 | launchers, settings | the reason for the shape becomes readable |
| 64–128 | about box, high-DPI panel | detail earns its place here |

A 1024 px master that only looks good at 1024 px is a failed icon: the panel never
shows it. Judge every candidate at 16 and 24 first; the big sizes are the easy
ones.

## Two tones, not two colours

One flat fill loses its internal structure as soon as the size drops, because the
edges between its parts are the only information there is and they land between
pixels. The fix is not more detail — it is two tones of the *same* hue, arranged
so the mark reads as one mass when small and as two parts when large.

The reference mark does exactly this: a lighter covert (`#f7bf43`) over deeper
primaries (`#e09a21`). At 16 px the two merge into a single gold wing; at 48 px and
up the feather rows separate. Two colours of *different* hue would read as two
objects at 16 px, which is why the shield variant is the wrong taskbar mark: at
16 px a shield in front of a wing is a blob with a dark patch.

Rules that follow:

- Pick the pair by lightness, not by hue contrast: check the sheet in grey.
- Never rely on a light-colour-on-white or dark-on-dark edge; judge on both panel
  colours, because the icon has no plate of its own and someone's theme is always
  the opposite of yours.
- One accent colour is enough, and it is the one thing that may leave the theme
  palette (brand colour is not a UI colour, so it lives in the generator, named).

## Fit the box, don't pad it

Padding is what makes an icon look small in a taskbar full of marks that fill
their square. Two decisions remove the problem:

- **Crop to the ink bounding box.** Measure the extremes of the actual geometry
  (or alpha, for a raster) and scale that box into the canvas. Never centre a
  "design canvas" whose art covers half of it.
- **Keep the margin thinner than the antialiasing fringe.** The reference uses 2
  units of 256 = 0.125 px at 16 px — invisible, so the mark spends every pixel it
  can. An emblem drawn inside the app is the exception: it wants an air gap (8
  units), because it is drawn on a panel with text next to it.
- **Scale uniformly.** Whatever slack is left on the short axis is the mark's own
  aspect ratio, not padding, and it is what keeps a wide mark from being stretched
  into a different shape. A 1.20-wide wing leaves slack top and bottom by
  arithmetic, and that is correct.

## Geometry that stays sharp: ribbons, not strokes

Hand-drawn outlines drift when scaled, because the pen width is a pixel decision
and there isn't one at 16 px. The parametric alternative in `templates/build.py`:

A **ribbon** is the outline of a quadratic curve whose half width follows a
profile: `hw(t) = width * (1 - t**taper)`. Both edges are offset from the same
spine, so the shape is defined by a start, a control point, an end and a width —
four numbers instead of forty path coordinates, and every one of them means
something.

- **Tips are points on the curve**, where the profile reaches zero width, so they
  stay razor sharp at any scale: nothing to re-sharpen when the raster is 16 px.
- **Roots get a round cap**, so a feather looks attached to the wing rather than
  cut off by the canvas edge or by the shape behind it.
- **Width profiles are shared** (`primary_root`, `primary_bulge`,
  `primary_taper`), so a decision about thickness is made once for the whole mark.
- **Painting order carries meaning**: primaries first, the covert band on top, so
  the plume always grows out of the band rather than overlapping it.

Stroke-based marks hit a floor: a 1-unit stroke in a 256-unit canvas is 0.06 px at
16 px, i.e. it vanishes. Anything thinner than about 1/16 of the canvas is
decoration the panel never sees.

## Detail budget

Things that cost a size step and buy nothing:

- text and letters (unreadable below 48, and it is a mark, not a badge)
- thin outlines, inner borders, hairline separations
- gradients and shadows (they read as dirt when scaled down; two flats do the same
  job with more edge definition)
- more than three distinct masses — the eye groups at most a few shapes at 16 px
- symmetry-breaking details smaller than 1/8 of the box

Things that pay: a strong diagonal, one clear silhouette, one light/dark split,
asymmetry that survives being squinted at.

## The three checks, in order

1. **Silhouette at 16 px.** Render a sheet and look only at the 16 px tiles — the
   leftmost column of `preview-<mark>.png`, the top row of a `contact.py` sheet.
   Name the object. If you cannot, the mark is not finished; nothing below helps.
2. **Both backgrounds.** A light mark on a light panel is invisible; a dark mark on
   a dark theme is a hole. `contact.py` puts the two side by side for this reason.
3. **Neighbours.** Put it next to the four icons already in the panel: same optical
   weight, not accidentally similar to an installed browser or file manager.

The generator's own `--preview` sheet is a build step, not a design step: it shows
what the current numbers produce, which is how a regenerated mark gets judged. It is
`audit.sh` that catches a mark whose rasters were never regenerated.

## Where the colours come from

Brand colours are the exception to "everything comes from the theme palette". Keep
them in the generator, named (`COVERT_FILL`, `PRIMARY_FILL`, `SHIELD_FILL`) and
commented with where they came from, and let the UI theme reference the mark
rather than the other way round. The palette rules for the rest of the app are in
the `gio-design` skill; this file only covers the case where the artwork, not the
widget, owns the colour.
