# Delegating mark design to a subagent

## Why this one step is delegated

Designing a mark is a search, not a decision. A reasonable round is five
candidates, each an SVG of 30–80 lines of coordinates, each judged by looking at
it at six sizes. Pull that into the calling context and the cost is a few thousand
tokens of numbers that are thrown away the moment one is chosen — plus one image per
candidate, and images do not compact.

Move the loop into a subagent and the caller pays for: one brief going out, one
contact sheet coming back, and the winning geometry as a dozen numbers. The
subagent's own context absorbs the rejections. Both design briefs need a
writing-capable role (`general-purpose`), against the usual advice for delegating:
the deliverable is *files on disk*, and prose describing an SVG is worse than the SVG.
The review brief stays read-only, because a verdict is text.

## Brief 1 — draw a mark (vector route)

```
task: |
  Design the application mark for <APP>, a <one-line description of what the app
  does and who uses it>. Produce candidate marks as SVG files, then pick the best
  and report.

  Read first: <abs path>/resources/skills/gio-icon/references/mark-design.md
  (what a mark has to survive at 16 px, and why flat single-colour fills lose
  their structure).

  Write candidates to /tmp/<app>-marks/cand-1.svg ... cand-5.svg. Constraints on
  every candidate:
  - viewBox="0 0 256 256", fill-only paths, NO strokes, no gradients, no filters,
    no text, no external references, transparent background.
  - Every path attribute on one line; the file must stay under 80 lines.
  - Two fills max: <primary> and <secondary> (use the two-tone rule from the doc).
  - Aim the mark at a taskbar: it must read as a silhouette at 16 px, and the ink
    should reach the edges of the box rather than sit in the middle of it.
  Then render and judge your own work:
    python3 <skill>/scripts/contact.py --label --out /tmp/<app>-marks/sheet.png \
        /tmp/<app>-marks/cand-*.svg
  Look at the sheet (read the image). Reject anything that turns to mush at 16 or
  24 px. Iterate at most 3 times.

  Report back, and keep it under 40 lines:
  - the path of the sheet and the file name of the winner, and why it wins at
    16 px specifically
  - the winner's geometry, in whichever of these two forms fits:
    (a) the two halves of a mark for templates/build.py: the tables (shapes, anchor
        and control points, width profiles, as numbers) and the layers() function
        that turns them into (fill, path, points). Every curve must report its own
        samples, because the points are what the canvas is fitted to;
    (b) if the mark is not naturally parametric, just its path, and say so: the
        caller will raster it to a master and use the "raster" key.
  - the runner-up and what is wrong with it
  Do not paste the SVG source of the losers.
```

`<skill>` and `<abs path>` are the directory holding this skill's `SKILL.md`; a
subagent has no conversation history, so write the absolute path in the task text.

Option (a) is the one worth pushing for. `templates/build.py` is parametric on
purpose: a mark expressed as numbers can be re-fitted, re-coloured and re-rendered
at every size by anyone later, and its ink box comes from the sampled geometry, so
the crop stays exact. Option (b) still produces a correct set —
`rsvg-convert -w 1024 -h 1024 winner.svg -o master.png` and `"raster": "master.png"`
— but the artwork then has a second master to keep in sync. What never works is
copying a raw SVG into the project as "the icon": one hand-tuned 256 px box that has
to be re-tuned by eye at 16 px, four times over, once per format.

## Brief 2 — crop a mark out of existing artwork

Use when the project already has artwork (a logo sheet, a mascot render, a
screenshot) whose outline is worth keeping. Cropping beats redrawing when the
artwork is good and beats delegating when the subagent has no vision on the
project's assets.

```
task: |
  <app> has existing artwork at <abs paths>. Choose the region of one of them that
  works as a 16 px taskbar mark, and produce a master PNG from it.

  Read first: <skill>/references/mark-design.md, then look at the artwork files.
  Decide what to keep by cropping, and say why that region reads at small sizes.
  Then:
    python3 <skill>/scripts/crop-mark.py <source> --box x0,y0,x1,y1 --out \
        /tmp/<app>-marks/master.png
  and check it at real sizes:
    python3 <skill>/scripts/contact.py --label --out /tmp/<app>-marks/sheet.png \
        /tmp/<app>-marks/master.png
  If it goes to mush at 16 px, adjust --box (tighter is usually better than
  larger) and repeat, at most 3 times.

  Report: the master path, the final --box, the source it came from, one sentence
  on why it survives 16 px, and what you would drop from the artwork to make it
  simpler.
```

The master lands in `assets/icons/` and becomes
`MARKS = {"app": {..., "raster": "master.png"}}`. The pipeline fits it to its own
ink box, so the crop's leftover padding does not matter; what matters is that the
master is high resolution, because it is the only copy of the detail left.

## Brief 3 — a second pair of eyes on the sheet

The cheapest review of a finished set, and the only check on whether the mark is
actually legible rather than merely correctly generated.

```task
Look at <abs path>/preview-app.png — the sheet `build.py --preview` writes: two
horizontal bands, dark panel above light panel, with the mark at 16, 24, 32, 48, 64
and 128 px running left to right as columns, each blown up pixel-perfect above its
own 1:1 sample. For each size, say whether the mark is recognisable as the same object,
and name the first size at which it stops being recognisable. Then give the two
changes, in coordinates or in numbers, that would most improve 16 px legibility.
Under 20 lines.
```

Run it as a `review` role if your model sees images. If it does not, the same brief
works through zen-mcp, which sends the file to a provider that does:

```sh
zbrowser --action chat --provider gemini \
  --upload_files /path/to/preview-app.png \
  --message "Rows are 16,24,32,48,64,128 px on dark and light. At which size does this mark stop being readable, and what two changes would most improve the 16 px version?"
```

Ask *which size fails*, not "is this nice": a size number is checkable, a
sentiment is not.

## What the caller keeps

- the contact sheet, for one look;
- the winning geometry, written into the `MARK` block;
- the master path, if the crop route was used;
- the runner-ups' file names, nothing more.

Nothing else from a design delegation belongs in the calling context. If the
subagent pasted its own SVG sources into the report, the delegation bought
nothing — send it back with the report shape corrected rather than reusing the
answer.
