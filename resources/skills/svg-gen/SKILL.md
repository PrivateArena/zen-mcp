---
name: svg-gen
description: Turn a raster, a URL, an existing SVG or an emoji into an editable, hand-drawn-looking .svg using the local Unlimited-SVG model (llama.cpp vision trace). Use instead of writing SVG path data by hand — one command returns the file plus a PNG a subagent can look at. Covers icon/logo prototyping, tracing an asset (huggingface/front assets, emoji, screenshots, scanned marks), simplifying a machine-made SVG, and verifying a trace without reading its source.
framework: llama-modchip
triggers:
  - raster to svg
  - vectorize
  - trace image
  - svg
  - logo
  - emoji
  - svg-gen
---

# Trace SVG (do not draw SVG)

Writing `d="M…"` costs ~300 tokens per path and still looks like a robot drew
it. The local Unlimited-SVG engine draws it in 20-55 s and spends **zero**
tokens of path data in your context: you get a file, a structural digest and a
PNG to look at.

```sh
# resolve the checkout that HAS the helper (branch unlimited-svg)
M=${MODCHIP_REPO:-}
for c in "$M" /media/jang/free/Deve3rd/llama-modchip /media/jang/ss512a/modchip-wt-svg; do
    [ -x "$c/modchip" ] && [ -f "$c/scripts/svg_helper.py" ] && M=$c && break
done
test -n "$M" || echo "no checkout with scripts/svg_helper.py: git worktree list"
```

## One command

```sh
"$M/modchip" svg run <input> -o out.svg      # → out.svg + out.svg.png + one JSON line
```

`<input>` is anything you actually have — the helper normalises it:

| input | what happens |
| :-- | :-- |
| `icon.png` `.jpg` `.webp` `.gif` `.bmp` | padded to the model's 2048² view |
| `https://…/logo.svg` `…/logo.png` | downloaded to `run/inbox/`, then as below |
| `logo.svg` | rasterised at 1024 px on white, cropped to the ink, re-centred |
| `text:🦀` `text:zen` | pango renders it, then cropped + centred — **monochrome** (this librsvg draws CBDT emoji as a grey glyph, measured); for colour trace a real `.png`/`.svg` |

The server autostarts (idles out after 300 s), so there is no `start` step and
no port to remember.

## Two rules

1. **Never `cat` / `read` the `.svg`.** A trace is 2-4 KB ≈ 900 tokens of
   coordinates you cannot verify by eye. `read` the **`.png`** instead — or hand
   the `.png` to a subagent (below) and keep the 900 tokens out of the session.
2. **Verify by looking, describing, not parsing.** Delegate the eyes:

   > Read the image `/tmp/out.svg.png`. LEFT panel = source, RIGHT panel = the
   > trace. In ≤6 lines: what each shows, verdict FAITHFUL / CLOSE / WRONG, and
   > the single worst defect. Do not read the .svg file.

   One 512 px sheet costs the *subagent* its image tokens and returns ~60 words.

## The envelope (what stdout means)

One JSON line, hard-capped at 1638 B:

```json
{"ok":true,"path":"out.svg","preview":"out.svg.png","bytes":3272,"sha256":"…",
 "valid":true,"warnings":[],"gen_tokens":1580,"wall_ms":53860,"mode":"icon",
 "digest":{"n_paths":14,"content_bbox":[62,192,962,831],"n_elements":{"path":14,…}},
 "source":"…/run/inbox/text-7224c588.png"}
```

`digest` is the edit map: `n_paths`, `content_bbox` (`bbox_source:
backdrop-dropped` = a full-frame background path was removed), `text_sample`
when the trace contains text. `source` appears only when the input was
URL/.svg/text. `gen_tokens` are the *model's* tokens, not yours.

Act on `warnings` instead of guessing:

| warning / error | meaning | do |
| :-- | :-- | :-- |
| `locked` | another trace holds the single-flight lock | wait, retry — never start a 2nd server |
| `image_not_consumed:…` | the server ignored the image | re-run `svg stop && svg run` |
| `no_preview:…` | rsvg-convert missing | `apt install librsvg2-bin` (trace still succeeded) |
| exit 1 `engine binary` | engine not built | `$M/scripts/build_svg_engine.sh` |
| exit 1 `Pillow` | python dep missing | `pip install pillow` |
| exit 75 RAM | < 13 GiB free at start / < 7 GiB at request | free RAM, or `MODCHIP_SVG_MIN_FREE_GIB=…` |
| `input renders blank on white` | nothing visible to trace | fix the input; the model otherwise traces confident nonsense |

## Editing a trace without reading it

Targeted, by name — the model emits named groups:

```sh
grep -o 'id="[^"]*"' out.svg                      # group vocabulary
grep -o 'fill="[^"]*"' out.svg | sort | uniq -c    # the palette, with counts
sed -i 's/fill="#000"/fill="#1c1c1c"/' out.svg     # recolour: no read needed
"$M/modchip" svg digest out.svg                     # still valid? still 14 paths?
```

Change one thing, then re-look (rule 2). Geometry edits you cannot do with a
`sed` are the case where reading 40 lines is legitimate — read `grep -n` output
first and read the range, not the file.

## Cost, so you can plan

cold first call ~50 s (mlock load + one graph allocation), warm trace 20-40 s
(~1000-1600 model tokens). `--mode icon|diagram|photo`, `--seed`,
`--temperature`, `--max-tokens 4096` (faster, coarser drafts).
`--preview both|trace|off`, `--preview-px 512`. `--text` for a human-readable
line instead of JSON. Long bails are bounded by `--timeout` (default 900 s).

## Recipes

```sh
# a mark from a glyph, three candidates, one sheet, one subagent look
for s in 1 2 3; do "$M/modchip" svg run text:🦀 -o /tmp/c$s.svg --seed $s --preview trace; done
python3 /media/jang/home/Deve/zen-mcp/resources/skills/gio-icon/scripts/contact.py \
    --label --out /tmp/sheet.png /tmp/c?.svg
# then delegate: "read /tmp/sheet.png, pick the best column, say why (<=5 lines)"

# simplify / hand-draw an existing SVG asset (any licence-permitted file)
"$M/modchip" svg run assets/logo.svg -o logo-rough.svg

# a raster you were only ever going to look at: keep the file, not the pixels
"$M/modchip" svg run ~/Downloads/mockup-144.png -o mark.svg --mode diagram
```

`--preview both` is the default and it is the one to use when fidelity matters:
the subagent can only call FAITHFUL/WRONG if it can see the source next to the
result.

## Also available, not needed

- MCP stdio tool: `$M/scripts/mcp_raster_to_svg.py` (published by `svg install`
  as `run/mcp_svg.json`, auto-attached by `./modchip claude`) — same tool, for
  MCP clients. `inline:"svg"` exists for humans; never ask for it.
- Chat TUI: `./modchip chat`, then `/image path.png` — same engine, injects a
  ≤1.8 KB `[svg-trace]` note.
- For shipping an icon *out* (`.icns`/`.ico`/`_NET_WM_ICON`/hicolor) that is
  `gio-icon`'s job; it consumes the `.svg` this skill produces.
