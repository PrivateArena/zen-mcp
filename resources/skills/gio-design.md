---
name: gio-design
description: Design UI for a Gio app — layout, scroll, theme/palette, the portable config.json beside the binary, and the Ctrl+= / Ctrl+- UI zoom.
license: Complete terms in LICENSE.txt
framework: "gio"
trigger: gio design
---

# Gio UI Design Notes for zen-cycle

## Scroll Speed Multiplier (`layout.List`)

The profile list uses a `layout.List` inside a scrollable sidebar. To multiply
scroll speed without cascading or clamp bounce:

**Pattern:** `ScrollBy` + settling debounce + boundary cap.

```go
type UIState struct {
    ScrollSettling bool
}

// In the Flexed callback containing the list:

if ui.ScrollSettling {
    ui.ScrollSettling = false
    return listLayout(gtx)
}

prevFirst := ui.ProfileList.Position.First
prevOffset := ui.ProfileList.Position.Offset
dims := listLayout(gtx)

m := scrollSpeed // configurable multiplier, 1.0 = default
if m > 0 && m != 1.0 {
    n := len(ui.AvailableProfiles)
    pos := ui.ProfileList.Position
    if n > 0 && pos.Length > 0 {
        avg := float64(pos.Length) / float64(n)
        d := float64(pos.First-prevFirst)*avg + float64(pos.Offset-prevOffset)
        if d > 0.5 || d < -0.5 {
            extra := d * (m - 1.0)
            // Cap at remaining scrollable distance to avoid clamp bounce
            if d > 0 {
                rem := float64(n-pos.First)*avg - float64(pos.Offset)
                if extra > rem {
                    extra = rem
                }
            } else {
                avail := float64(pos.First)*avg + float64(pos.Offset)
                if -extra > avail {
                    extra = -avail
                }
            }
            items := float32(extra / avg)
            if items != 0 {
                ui.ProfileList.ScrollBy(items)
                ui.ScrollSettling = true
                gtx.Execute(op.InvalidateCmd{})
            }
        }
    }
}
```

**Why not alternatives:**
- `ScrollBy` without debounce → cascading: the ScrollBy modifies Position,
  next frame detects that change as a "user scroll" and applies ScrollBy again
  → infinite loop / ghosting.
- Post-Layout direct `Position.Offset` modification → one-frame delay, and
  pushing past content bounds triggers Gio's internal `nextDir()` clamping
  which creates a bounce-back oscillation.
- Pre-Layout accumulated offset → same clamp bounce issue.
- Pointer event interception → Gio's area hierarchy makes it unreliable;
  a handler at the Flexed level does not consistently receive scroll events
  that the list's internal `gesture.Scroll` processes.

## Toast/Status Overlays

Use `layout.Stack{Expanded, Stacked}` — never `layout.Flex` with a status bar
rigid — so status messages overlay content without pushing it down.

```go
layout.Stack{}.Layout(gtx,
    layout.Expanded(func(gtx C) D {
        return drawContent(gtx, ...)
    }),
    layout.Stacked(func(gtx C) D {
        if msg != "" {
            return layout.Inset{...}.Layout(gtx, func(gtx C) D {
                return drawAlert(gtx, ...)
            })
        }
        return D{}
    }),
)
```

`layout.Stacked` positions at the top-left of the Stack — use `layout.Inset`
to place it where desired.

## List Scroll Position Persistence

Store `layout.List` **inside UIState** — never create a new one per frame.
Otherwise scroll Position resets every frame.

```go
type UIState struct {
    ProfileList layout.List // persists scroll Position
}
```

Then reuse it in every frame:
```go
dims := ui.ProfileList.Layout(gtx, len(items), func(gtx C, i int) D {
    return renderItem(gtx, items[i])
})
```

## Background Fill for List Items

Use `paint.FillShape` with `clip.Rect{Max: gtx.Constraints.Min}` inside a
`layout.Expanded` child. Do NOT use `clip.Rect{Max: gtx.Constraints.Min}` at
the outer scope — on the first frame `Constraints.Min` is (0,0) and clips to
nothing.

```go
layout.Stack{}.Layout(gtx,
    layout.Expanded(func(gtx C) D {
        paint.FillShape(gtx.Ops, bgColor, clip.Rect{Max: gtx.Constraints.Min}.Op())
        return D{Size: gtx.Constraints.Min}
    }),
    layout.Stacked(func(gtx C) D {
        return layout.Inset{...}.Layout(gtx, func(gtx C) D {
            return label.Layout(gtx)
        })
    }),
)
```

## Compact Layout Heuristics

- Use `unit.Dp(8-12)` for spacers/insets instead of the default `16-24`.
- Use `material.Body2` instead of `Body1` for profile names.
- Reduce item padding: `Inset{Top: 6, Bottom: 6, Left: 12, Right: 12}`.
- `layout.Spacer{Height: 4-8}` between sections.

## Config Pattern

Store user-facing settings directly in the JSON-backed `Config` struct.
Validate on load with zero-value guards:

```go
type Config struct {
    ScrollSpeed float64 `json:"scroll_speed"`
}

func LoadConfig() *Config {
    // ...
    if cfg.ScrollSpeed <= 0 {
        cfg.ScrollSpeed = 1.0
    }
    return &cfg
}
```

Avoid embedding config in UIState; pass it as a parameter to draw functions.
The theme is one such setting (`theme`: a name, see Theme Design below).

Where the file lives, what a broken one does, and where a `Ctrl+=` is written back:
see *Portable `config.json`* below. That section is a must-have, not a refinement.

## Selecting a value (combo box)

A setting that takes one of a few names — `theme`, a profile, a log level — reads as a combo
box, and gioui v0.10 ships none: its material set has buttons, editors, lists, radio
buttons, sliders and switches, and nothing that chooses one of N. Use
`github.com/gunir/gio-select` (package `selects`), whose menu **floats** — laid out at the
box's position, deferred to the end of the frame, so the tree keeps the size of the closed
box and nothing under the menu moves.

Read the `gio-select` skill before wiring one in. The ownership is the other way round from
material's widgets: the widget owns its click targets, its popup layer and its change flag,
and your code owns the entries, the value the box stands for, and `Escape`. Map the palette
below to its `Style` in one function, so a live theme switch reaches it the way it reaches
everything else.

## Theme Design

Gio itself ships four colours per `material.Theme` (`material.Palette`: `Bg`, `Fg`,
`ContrastBg`, `ContrastFg`) and no others: every other surface, state colour and
veil is the program's own. Treat the whole set as **one data structure per theme**,
so a new theme is one block of literals plus one registry line, never a code hunt
through the draw files.

**Three layers, one writer per decision:**

| Layer | Holds | Must never hold |
|---|---|---|
| config (`config.json`) | the theme **name** | a colour |
| `theme.go` | `Palette` (name → colours), the registry, derived colours | an opinion about which name is in play |
| frame (`syncTheme`) | `material.Theme`'s four slots; hands the `Palette` to widgets | a colour literal |

The load-bearing rule: **no colour literal outside `theme.go`**. The colours that
stay outside are an icon's own brand colour, and those are named in the test that
checks the rule. This is what prevents the classic dark-mode bug — secondary text
"faded" towards white is invisible the moment the page goes dark, and a draw site
that hardcoded `0x666666` cannot be fixed by a palette switch.

### The palette type

```go
type Palette struct {
    Name string // what the user typed, what a settings list shows
    Dark bool   // the page is dark: the only structural fact layout needs

    // material's four: everything material draws (buttons, editors, caret,
    // selection, text) comes from these.
    Bg, Fg, ContrastBg, ContrastFg color.NRGBA

    // the surfaces material has no name for
    Surface   color.NRGBA // a raised box: a button face, a dialog card
    Recessed  color.NRGBA // the box behind an absent icon, a tab strip
    Field     color.NRGBA // an input box's background
    FieldLine color.NRGBA // an input box's underline, a separator

    // secondary text and state
    Muted                 color.NRGBA
    OK, Warn, Error, Accent color.NRGBA

    Scrim color.NRGBA // the veil behind an open dialog
}
```

Keep it a **value type with comparable fields** (no slices, no maps): `p == u.pal`
is then the entire "did the theme change" test, and copying fourteen colours is
cheaper than the discipline the type buys.

Literals go through one helper so a theme block stays dense — `color.NRGBA{R: 242,
G: 242, B: 242, A: 255}` per line is three times the text for the same number:

```go
func rgb(v uint32) color.NRGBA {
    return color.NRGBA{R: uint8(v >> 16), G: uint8(v >> 8), B: uint8(v), A: 0xff}
}

var light = Palette{
    Name:       "light",
    Bg:         rgb(0xffffff),
    Fg:         rgb(0x1b2126),
    ContrastBg: rgb(0x3f7fbf), // stated, not inherited: material's default palette
    ContrastFg: rgb(0xffffff), // is not part of your contract
    Surface:    rgb(0xe3e8ed),
    Recessed:   rgb(0xd7dde3),
    Field:      rgb(0xffffff),
    FieldLine:  rgb(0xb6c0c8),
    Muted:      rgb(0x5f6b73),
    OK:         rgb(0x2e9e5b),
    Warn:       rgb(0xc6912f),
    Error:      rgb(0xd05a5a),
    Accent:     rgb(0x3f7fbf),
    Scrim:      color.NRGBA{R: 0, G: 0, B: 0, A: 0x60},
}
```

A dark palette is **not** the light one inverted: the light scheme's `0x207030`
green on a `0x232629` page measures 2.9:1, so the dark accents are the light ones
with their lightness raised until they read on their own page. `ContrastFg` (ink on
a filled control) is hand-picked, never computed — a bright cyan like `0x00c8ff` is
still "dark enough for white text" to a naive luminance rule, and that is a contrast
failure with a name on it.

### Registry

```go
const DefaultTheme = "light"

var palettes = map[string]Palette{
    "light":   light,
    "dark":    dark,
    "cobalt2": cobalt2,
}

// PaletteNames is sorted: it feeds a settings list and the "unknown theme" message.
func PaletteNames() []string {
    names := make([]string, 0, len(palettes))
    for n := range palettes {
        names = append(names, n)
    }
    sort.Strings(names)
    return names
}

// ResolveTheme never fails: a typo in a config file must not stop the window from
// opening. The caller that read the file warns; this one only paints.
func ResolveTheme(name string) Palette {
    if p, ok := palettes[name]; ok {
        return p
    }
    return palettes[DefaultTheme]
}
```

Key the map with the **config package's constants** (`config.ThemeDark: darkPal`),
not string literals — renaming a setting then breaks the build here, and a test
covers the other direction (a name config allows that has no palette).

### Derive instead of adding slots

A palette names colours; everything else is arithmetic on them. Three helpers cover
most of a real UI:

```go
// mix blends a towards b by t.
func mix(a, b color.NRGBA, t float32) color.NRGBA {
    return color.NRGBA{
        R: byte(float32(a.R)*(1-t) + float32(b.R)*t),
        G: byte(float32(a.G)*(1-t) + float32(b.G)*t),
        B: byte(float32(a.B)*(1-t) + float32(b.B)*t),
        A: byte(float32(a.A)*(1-t) + float32(b.A)*t),
    }
}

// Faded is the house style for secondary text: the foreground, part of the way
// towards Muted — a named floor, not the page, because on a mid-grey page
// black faded 55% towards #d4d4d4 is #808080, which is 2.7:1: secondary text
// written in the page itself.
func (p Palette) Faded(t float32) color.NRGBA { return mix(p.Fg, p.Muted, t) }

// Dim fades one of the palette's own colours: a greyed-out accent, a disabled fill.
func (p Palette) Dim(c color.NRGBA, t float32) color.NRGBA { return mix(c, p.Bg, t) }

// Tint is the cheap chip background: a saturated colour, mostly transparent.
func Tint(c color.NRGBA, alpha byte) color.NRGBA { c.A = alpha; return c }
```

Derived backgrounds come from the pair the theme already agrees on:

```go
func (p Palette) Selected() color.NRGBA { return mix(p.Bg, p.ContrastBg, 0.12) }
func (p Palette) Hover() color.NRGBA    { return mix(p.Bg, p.ContrastBg, 0.06) }
```

A state chip is `Tint(p.OK, 40)` behind a label drawn in `p.OK` — a saturated fill
with white ink is for `ContrastBg` and nothing else. Draw it with the same
`Stack{Expanded paint, Stacked label}` shape as *Toast/Status Overlays* and
*Background Fill for List Items*.

`Scrim` is where the `Dark` flag earns its place: a black veil at `A: 0x60` dims a
white page, but on a `0x0a0a0a` page a black veil moves the page 1.05:1 at any
alpha, which is no veil at all. On the very dark profiles the veil is the palette's
own text colour at low alpha (`color.NRGBA{R: 0xe6, G: 0xf1, B: 0xff, A: 0x1a}`) and
the page washes pale — the only direction it can move.

### Sizes and spacing are theme data too

```go
type Spacing struct{ XXS, XS, SM, MD, LG, XL unit.Dp }

var Space = Spacing{XXS: 2, XS: 4, SM: 8, MD: 12, LG: 16, XL: 24}
```

One scale, referenced everywhere — the *Compact Layout Heuristics* numbers live in
`Space`, not in `unit.Dp(8)` sprinkled through the frame. Text size is
`m.TextSize = unit.Sp(14)` on the theme, and a user's text zoom is **not** a palette
edit: scale the `unit.Metric` so glyphs and the boxes holding them move together

```go
func zoomed(m unit.Metric, k float64) unit.Metric {
    if k == 1 {
        return m
    }
    f := float32(k)
    return unit.Metric{PxPerDp: m.PxPerDp * f, PxPerSp: m.PxPerSp * f}
}
```

### Fonts: material registers none

`material.NewTheme()` installs no font faces, so text is invisible on a system that
lacks the Go font collection. Register it on the theme you build:

```go
m := material.NewTheme()
m.Shaper = text.NewShaper(text.WithCollection(gofont.Collection()))
```

Bundling `gofont` is also what keeps a single portable binary a single portable
binary.

### Applying it to material (and switching live)

Build the `material.Theme` once; write its palette whenever the name changes, and
hand the `Palette` value to the widgets that draw with it.

```go
type UI struct {
    th  *material.Theme
    pal Palette
    rows rowList // widgets that paint: they hold a Palette, not colours
}

// syncTheme is the only writer of the theme's colours. Called once per frame, and
// a no-op until the name actually changes.
func (u *UI) syncTheme(p Palette) {
    if p == u.pal {
        return
    }
    u.pal = p
    u.th.Palette = material.Palette{
        Bg: p.Bg, Fg: p.Fg, ContrastBg: p.ContrastBg, ContrastFg: p.ContrastFg,
    }
    u.propagate(p) // every drawing struct gets the new value
}
```

In the frame: `u.syncTheme(ResolveTheme(m.ThemeName()))`, where `ThemeName()` is the
model's answer to the config value. Drawing helpers take what they need:
`func row(gtx C, p Palette, …)`, never `ui.Current`.

### Switching: the config file is the switch

```json
{ "theme": "cobalt2" }
```

Validate on load against the registry, and **say the fallback out loud** — a typo
that silently becomes the light window is a bug the user cannot debug:

```go
if _, ok := palettes[cfg.Theme]; !ok {
    notes = append(notes, fmt.Sprintf(
        "unknown theme %q in %s; using %q (known: %s)",
        cfg.Theme, path, DefaultTheme, strings.Join(PaletteNames(), ", ")))
    cfg.Theme = DefaultTheme
}
```

`"auto"`: keep the keyword as the config default, and let it resolve to
`DefaultTheme`. Gio exposes no portable dark-mode hint, and reading desktop config
files or shelling out to a portal costs you the platforms where the answer is not
there — so the portable design is one good default plus a name the user can set.
If a platform tier does want to answer, put `SystemScheme() string` (returning `""`
when it has no cheap answer) in `main` or a `desktop` package and feed it through
the same `ThemeName()`; **never** into `ui`, which must stay testable and
file-system-free.

### Contract tests

The palette is data, so the palettes are testable without a window. Keep WCAG 2.1's
relative luminance and contrast ratio in the test file and assert the pairs that
actually get painted:

```go
func TestEveryPaletteReads(t *testing.T) {
    const textBar, controlBar, surfaceBar = 4.2, 3.0, 1.2
    for name, p := range palettes {
        t.Run(name, func(t *testing.T) {
            if r := contrast(p.Fg, p.Bg); r < textBar {
                t.Errorf("fg on bg: %.2f", r)
            }
            if r := contrast(p.ContrastBg, p.Bg); r < controlBar {
                t.Errorf("control vs page: %.2f", r)
            }
            if r := contrast(p.ContrastFg, p.ContrastBg); r < textBar {
                t.Errorf("ink on filled control: %.2f", r)
            }
            if r := contrast(p.Faded(0.35), p.Bg); r < textBar {
                t.Errorf("secondary text: %.2f", r)
            }
            for _, ink := range []struct {
                n string
                c color.NRGBA
            }{{"muted", p.Muted}, {"ok", p.OK}, {"warn", p.Warn}, {"error", p.Error}} {
                if r := contrast(ink.c, p.Bg); r < textBar {
                    t.Errorf("%s on page: %.2f", ink.n, r)
                }
            }
            if r := contrast(p.Surface, p.Bg); r < surfaceBar {
                t.Errorf("surface is a smudge, not a surface: %.2f", r)
            }
            if r := contrast(p.Recessed, p.Bg); r < surfaceBar {
                t.Errorf("recessed is a smudge: %.2f", r)
            }
        })
    }
}
```

Three more assertions pay for themselves:

- **measured sites, not the page**: text on a selected row sits on
  `mix(p.Bg, p.ContrastBg, 0.12)`, and text on a notice strip sits on the tint —
  check the real surface, which is where a shipped theme fails;
- **registry completeness**: every theme name the config package allows has a
  palette, and every palette slot is read by at least one draw site (a colour
  nobody paints is a colour that silently drifts);
- **no stray colour literals**: scan the package for `color.NRGBA{`/`rgb(0x` outside
  `theme.go` and fail on any hit that is not on the allow-list of brand colours.

Also worth a test: the bars above are the worst shipped ratio minus a hair, so a
new profile is not allowed to be *better than nothing* — it has to be better than
what already ships.

### Anti-patterns

- **`var Current *Theme` + `SetTheme(name)`** (zen-valkyrie): a mutable global that
  draw sites reach past their parameters. A settings dialog races the frame, a test
  cannot hold two themes, and `ApplyFontScale` edits the registered palette for the
  lifetime of the process. Pass the `Palette` down; scale text with `unit.Metric`.
- **A slot per widget** (`TabBG`, `HlCosExcept`): name the *semantic* role
  (`Recessed`, `Warn`). Two slots holding one colour is two places to edit, and the
  second one is always missed.
- **A colour field in the model**: the model decides *which* palette the window
  wears; only `theme.go` knows what it looks like.
- **Computing colours at construction**: a widget that caches
  `var hover = mix(...)` in a field keeps the old theme after a switch. Store the
  `Palette` value, derive at draw time.
- **`NewTheme()` per frame** to apply a theme: rebuilds the shaper, and throws away
  the `if p == u.pal { return }` cheap path.
- **Reading the desktop from `ui`**: it makes the package untestable and undoes
  portability; keep the answer a string handed in.

## Portable `config.json` (next to the binary)

Read the `portable-design` skill for the recipe — binary directory, then working directory, then
the user's config directory; a `portable.dat` marker pins the app to its own folder; say which
file won. This section is what a **windowed** app adds on top of it, for two reasons: a Gio app
has a second writer of the file (the user, through a keypress and a slider), and a settings file
the app cannot read must still leave the user with a window.

Everything below ships somewhere in `zen-def/internal/config`, `zen-ufw/internal/config` and
`zen-cap/cmd/autopad/project`; where the three disagree, the disagreement is named.

**Must-have checklist** — grade a new app against this list:

1. One candidate list; the first **existing** file wins.
2. The winner is the write target for the life of the process — never re-search at save time.
3. The two directories a test cannot move (the executable's, the working one) are **injected**.
4. `portable.dat` beside the binary removes the user-config candidate, read and write both.
5. Six verdicts are notes, never a crash: missing, empty, corrupt, unreadable, out-of-range, unknown key.
6. A file the app cannot parse is never overwritten.
7. `Save` is atomic: unique temp in the same directory, fsync, chmod, rename.
8. The winning absolute path plus the rule that chose it is printed once at startup **and** named in the UI.
9. The file is read ONCE per process, in `main`, and handed to the model as a value.
10. An inspection path (`--version`, `--help`, `--probe`, `--selftest`) returns before the load, so reading does not create.

### The binary directory, without mistaking an install for `go run`

```go
// BinaryDir is where a portable settings file belongs. os.Args[0] would be wrong
// when the shell resolved a PATH entry; a `go run` binary lives in a temp folder
// whose settings vanish with it, so a build inside the temp folder reports the
// working directory instead.
func BinaryDir() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	if real, err := filepath.EvalSymlinks(exe); err == nil {
		exe = real // a launcher link must not move the settings to the link's target
	}
	dir := filepath.Dir(exe)
	if tempChild(dir, os.TempDir()) {
		if wd, err := os.Getwd(); err == nil {
			return wd, nil
		}
	}
	return dir, nil
}

// tempChild is containment, tested twice: dir == tmp, or dir under tmp with a
// separator. A substring test on "go-build" fires for an install at
// /opt/go-build/app, and a bare prefix test on os.TempDir() moves the settings of
// an install at /tmp2/app to the working directory — both steal the settings of
// a program that never asked to be portable.
func tempChild(dir, tmp string) bool {
	if dir == "" || tmp == "" {
		return false
	}
	tmp = filepath.Clean(tmp)
	return dir == tmp || strings.HasPrefix(dir, tmp+string(filepath.Separator))
}
```

`zen-def` still uses `strings.Contains(exe, "go-build")`; `zen-ufw` and `autopad` both moved to the
containment test and each wrote the reason in the comment above it. Resolve symlinks: a
`run.sh -> ../elsewhere/real.sh` launcher otherwise reads the settings of the directory it was
copied out of.

### The candidate list

```go
type Options struct {
	BinaryDir string // "" finds it
	WorkDir   string // "" asks os.Getwd
	UserDir   string // "" asks os.UserConfigDir + the app name
	Logf      func(string, ...any)
}

// fill resolves each directory ON ITS OWN: a session with no $HOME (launched by a
// file manager, or a test that cleared the environment) still has an executable
// directory worth looking in, and losing the portable location over an
// unresolvable $HOME is the worse failure.
func (o Options) fill() Options { /* three independent ifs */ }

func (o Options) candidates() []Location {
	dirs := []dirLayer{{o.BinaryDir, "binary directory"}, {o.WorkDir, "working directory"}}
	if !portable(o.BinaryDir) { // a file named portable.dat, and not a directory
		dirs = append(dirs, dirLayer{o.UserDir, "user config directory"})
	}
	var out []Location
	seen := map[string]bool{}
	for _, d := range dirs {
		if d.dir == "" {
			continue
		}
		p, err := filepath.Abs(filepath.Join(d.dir, "config.json"))
		if err != nil {
			p = filepath.Join(d.dir, "config.json")
		}
		p = filepath.Clean(p)
		if seen[p] {
			continue // the `go run` case: the fallback makes BinaryDir == WorkDir
		}
		seen[p] = true
		out = append(out, Location{Path: p, Layer: d.layer})
	}
	return out
}
```

Use `os.UserConfigDir()` for the third layer, not a hand-built `$HOME/.config`: it is
`$XDG_CONFIG_HOME/app` on Linux, `%AppData%/app` on Windows, `~/Library/Application Support/app` on
macOS, and it is the layer most likely to be unresolvable (no `$HOME`, a file manager that passed
none) — which is why the layers resolve independently. Absolutise and `Clean` every candidate: the
path is printed to the user and it is the dedupe key.

### The winner is the writer

One type carries the path, the rule, and whether a file was there:

```go
type Location struct {
	Path  string
	Layer string // "binary directory" — the phrase a user reads
	Found bool   // false: this is where a change WOULD go
}

func (l Location) String() string {
	if l.Found {
		return fmt.Sprintf("%s (%s)", l.Path, l.Layer)
	}
	return fmt.Sprintf("%s (%s, not present)", l.Path, l.Layer)
}
```

A layer name is a string for exactly that reason: it ends up in a line the user reads. A zoom
keypress then writes the file the user edited, from any working directory, which is the whole
promise of "keep it beside the binary". Re-searching at save time breaks it: the process was
started from `$HOME`, the user `cd`-ed, and the change lands in a third file.

### A file you cannot read is a file you must not write

```go
var ErrUnreadable = errors.New("config file cannot be read as JSON: fix or delete it")

func (c *Config) Save() error {
	if c.unreadable != nil {
		return fmt.Errorf("%w (%s)", ErrUnreadable, c.path)
	}
	// ... atomic write
}
```

A parse failure sets `unreadable` and the app runs on defaults, visibly. Two rules follow from
that, and they are the difference between "the app survived" and "the user's settings survived":

- **corrupt stops the search.** `zen-ufw` and `autopad` both return on the first broken candidate
  rather than falling through to the next directory: silently preferring `$HOME`'s file because the
  portable one had a missing comma is how settings get replaced.
- **a refusal is per candidate, and the policy differs by verdict.** `autopad` has five states
  (`absent`, `blank`, `ours`, `theirs`, `broken`): a *foreign* file is skipped with a note and the
  search continues, a *broken* one stops the search. Only `ours`/`blank` may be written.

Skip a path whose `Stat` says it is a **directory**, and bound the read before the buffer grows:

```go
func readBounded(path string, limit int64) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("%s is over the %d-byte bound; not read", filepath.Base(path), limit)
	}
	return data, nil
}
```

One megabyte is generous for a dozen keys. An over-cap file is *not* `os.ErrNotExist`: it becomes an
unreadable one, so it is neither used nor overwritten.

### Every bad file is a note

| Input | Value | Note | Writes later? |
|---|---|---|---|
| absent everywhere | defaults | "no settings file yet; a change would be written to `<path>`" | yes, to the chosen target |
| empty or whitespace | defaults | "`<path>` is empty; using the defaults" | yes, into that file |
| `{}` | defaults | quiet (it parses) | yes |
| malformed JSON | defaults | "not valid JSON (`<err>`), using the defaults" | **no** — refused by name |
| unreadable (mode, EISDIR, over cap) | defaults | "could not read `<path>` (`<err>`), and it will NOT be overwritten" | **no** |
| out of range | clamped | "`zoom` 40.000 is outside 0.70…2.40; using 2.40" | yes, the clamped value |
| unknown key | ignored | "a key this program does not know; it is dropped on the next change" | dropped, loudly |

Two details are load-bearing:

- **`0` means absent** for a numeric key (`clampNote`, `clampFloat`, `ClampZoom` all do it), which is
  why `config.json.example` must carry the shipped default and not `0` — and why a key whose real
  zero matters (`"wrap": false`) is a `*bool`, not a `bool`.
- **clamp and say**: silently moving a number the user typed is the same failure class as silently
  renaming their theme. `NaN` is not comparable, so a NaN-safe guard is `!(z > 0)`, not `z <= 0`.

### Save, in one shape

```go
data, err := json.MarshalIndent(c, "", "  ")
if err != nil {
	return err
}
data = append(data, '\n') // the file is hand-edited; keep it diffable

if err := os.MkdirAll(filepath.Dir(c.path), 0o700); err != nil {
	return err
}
// A UNIQUE temp name, in the same directory (so the rename cannot cross a
// filesystem), because two instances sharing a portable folder must not rename
// each other's half-written file.
tmp, err := os.CreateTemp(filepath.Dir(c.path), "config.json.tmp*")
if err != nil {
	return err
}
name := tmp.Name()
defer func() { _ = os.Remove(name) }() // a no-op once the rename has happened
if _, err := tmp.Write(data); err != nil {
	_ = tmp.Close()
	return err
}
if err := tmp.Sync(); err != nil { // a crash mid-save must not leave half a file
	_ = tmp.Close()
	return err
}
if err := tmp.Close(); err != nil {
	return err
}
if err := os.Chmod(name, modeOf(c.path)); err != nil {
	return err
}
return os.Rename(name, c.path)
```

`modeOf` is the one place the three apps differ: `zen-def` keeps an existing file's mode (a user who
narrowed `config.json` to `0600` must not have it widened back by a keypress), while
`zen-ufw`/`autopad` always `0600` — which quietly *narrows* a `0644` file on the first save.
Preserve-what-is-there, `0600` for a new file, is the answer that never changes the user's intent.
Decide the mode **before** the write (`os.WriteFile`/`CreateTemp` apply the mode only when they
create), and `Chmod` the temp explicitly: a leftover temp from an interrupted write keeps its own
mode. A surviving `config.json.tmp*` is a bug worth a test.

### Where a brand-new file goes

An **existing** file outranks an absent one, so a machine that already has
`~/.config/app/config.json` keeps using it even after you drop a `portable.dat`. For **creation**,
walk the candidates in priority order and take the first whose directory can be written:

```go
// writableDir reports whether a settings file could be created in dir. A real
// probe would mean writing in the user's folders on every start; a read-only
// mount or an ACL can lie about the answer anyway. An absent directory counts as
// writable when its parent is, because Save creates it with MkdirAll.
func writableDir(dir string) bool {
	fi, err := os.Stat(dir)
	if err != nil {
		if dir == "." || dir == "" || !strings.Contains(dir, string(filepath.Separator)) {
			return false
		}
		return writableDir(filepath.Dir(dir))
	}
	return fi.IsDir() && (runtime.GOOS == "windows" || fi.Mode().Perm()&0o200 != 0)
}
```

`zen-def`/`autopad` therefore land in `bin/` on a normal build (the binary directory *is* writable),
while `zen-ufw` routes a new file to the user directory unless `portable.dat` is present, on the
grounds that beside a system-installed binary needs root. Both are defensible; three things are not:

- creating the file at **startup** — create it on the first change, or never;
- naming a directory that cannot hold it, so the save error says "no such file": name the path you
  tried (`autopad` keeps the binary path when `portable.dat` pins the folder, even when it is
  unwritable, precisely so the error is honest instead of writing where the marker says not to);
- letting the *working directory* win silently when the app is launched from a folder whose
  `config.json` belongs to something else — see the fingerprint below.

### The struct is the writer: a patch, not a merge

`Save` marshals the struct, so the file is regenerated from what the program models. Two
consequences, both handled in the config package:

1. **a key is a patch of a shipped default.** The default lives as a Go constant plus the accessor
   that answers it when the pointer is nil; the file says nothing about a key the user never
   mentioned. Store **what the file said**, never a derived result, or one keypress expands the
   user's three hand-written lines into the twelve the program merged.
2. **a key the struct does not model is erased on the next write.** Either keep the unknown keys
   (`map[string]json.RawMessage` alongside the struct) or name them and say they are coming off:
   `var settingKeys = map[string]bool{...}`, asserted equal to the struct's json tags by a test, so a
   new field that forgets its registration fails a test instead of silently warning about itself.

When the app lives inside a repository that has its own `config.json` (any monorepo tool), a foreign
file can sit in the working-directory candidate. `autopad` derives an **ownership fingerprint** and
refuses to read or write a file that names none of its keys:

```go
// autopadKeys are the top-level keys Config writes — the fingerprints that mark a
// config.json as THIS program's. Derived from the struct's own json tags so a new
// field cannot be forgotten by the ownership test, and dropping the one key the
// host repo shares, so a file whose only common key is that one is not evidence.
var autopadKeys = configKeyFingerprint()

func configKeyFingerprint() []string {
	var out []string
	t := reflect.TypeOf(Config{})
	for i := 0; i < t.NumField(); i++ {
		tag := strings.Split(t.Field(i).Tag.Get("json"), ",")[0]
		if tag == "" || tag == "-" || tag == "shared_with_the_host" {
			continue
		}
		out = append(out, tag)
	}
	return out
}

// jsonKeySet decodes into map[string]json.RawMessage: the key NAMES are the
// evidence, and the values are never decoded.
```

### Read once, say it out loud

```go
// The settings are read ONCE, here, and handed to the Model: the window geometry
// and every behaviour default are then the same values, and a second load in the
// same process could disagree with the first.
cfg, notes, where := config.Load(opts)
// A search across three locations that prints nothing is a mystery the user has
// to debug, so the winner and every repair are said out loud.
for _, n := range notes {
	fmt.Fprintln(os.Stderr, "app:", n)
}
model := ui.NewModel(cfg, where)
```

Two startup lines earn their place: which file is in charge ("settings loaded from `<abs path>`
(binary directory)" / "no settings file yet; a change would be written to `<path>`"), and the theme
verdict. Print them to **stderr**, and put the settings path where the *window* can show it — a user
who presses `Ctrl+=` and wonders which file just changed is in the window, not the terminal. An
inspection path must return before the load:

```go
if *probeFlag {
	return probe() // an inspection of the firewall must not create a settings file
}
```

or pass an empty path, which is how `autopad --selftest` disables persistence entirely.

### Tests worth their keep

Each of these is a real test in one of the three apps, with the invariant it pins:

- **the whole ladder**, one table: which candidate wins for each combination of present/absent, and
  that `Path()` is the winner's;
- **the lock**: with `portable.dat`, no user-directory candidate exists at all — and after a save,
  assert the user file was **not** created (`os.Stat` → `IsNotExist`);
- **dedupe**: `BinaryDir == WorkDir` yields one candidate (the `go run` case);
- **`LoadFrom`/`Options`**: the whole point of the seam — "a test cannot move its own binary";
- **round-trip**: `Save` then `Load` gives an equal struct, the file ends with a newline, no
  `config.json.tmp*` survives, and the mode is what was promised;
- **the corrupt file is byte-identical afterwards**, and the error `errors.Is(err, ErrUnreadable)`;
- **an unwritable directory** moves the target, and `Found` stays false;
- **key sets == struct tags**, and **`config.json.example`** decodes with `DisallowUnknownFields`,
  needs no repair, and carries the shipped defaults in the keys that have no `omitempty`;
- **notes are deterministic** (a map iteration would otherwise make a golden note flaky).

### Anti-patterns

- **`os.Args[0]`** for the binary directory.
- **Reading the config inside `ui`** — same rule as *Reading the desktop from `ui`*: it makes the
  package untestable and file-dependent. `ui` takes a `Settings` value; `main` produces it.
- **A `--config` flag that bypasses the safety checks** silently: accept it, but say which keys came
  from defaults, and keep the refuse-to-overwrite rule armed — `--config` pointing at the host
  repo's config must still fail loudly.
- **Saving on exit only**: a window killed by a compositor, a crash, or a `Close()` that never returns
  loses every change. Persist per accepted change.
- **`os.WriteFile(path, ...)`**: not atomic; a crash mid-write leaves a file the next run refuses.
- **A `sync.Once` cache of the path** shared by load and save: the load answer *is* the save answer,
  so store it in the `Config`/`Location`, not in a second resolver.

## Ctrl `+` / `-`: zoom the metric, not the font

The app must be readable the moment it opens, and it must be fixable without opening a file or a
menu. The whole feature is two lines of arithmetic, a filter list, and the discipline to keep the
number in the config struct:

```go
// zoomed scales a frame's dp and sp conversions. Every size in a Gio program is a
// unit.Dp or unit.Sp converted through gtx.Metric, so multiplying the metric grows
// the glyphs AND the boxes holding them — a browser zoom, not a font-size bump.
// Both ratios move by the SAME factor, which keeps the user's own ratio between
// font scaling and pixel density: on X11 Gio reports one number for both, on
// Wayland and Android PxPerSp carries a separate font scale, and a zoom that moved
// only PxPerDp would flatten that choice to 1:1.
func zoomed(m unit.Metric, k float64) unit.Metric {
	if k == 1 || k <= 0 { // 1 is a no-op; <= 0 is an unset value (a bare layout.Context)
		return m
	}
	f := float32(k)
	return unit.Metric{PxPerDp: m.PxPerDp * f, PxPerSp: m.PxPerSp * f}
}
```

Applied at **one** site, replacing the metric for the frame, and never as
`th.TextSize = unit.Sp(14 * zoom)` — a text-only zoom leaves every fixed-dp inset, column width and
row height behind, so labels truncate instead of growing. `material`'s `TextSize` and `FingerSize`
keep scaling for free, because they are dp/sp values read through the scaled metric.

**Must-have checklist:**

1. `=` / `+` grow, `-` / `_` shrink, `0` resets; **both spellings** of each pair are registered.
2. `Required: key.ModShortcut` — never `key.ModCtrl` — plus `Optional: key.ModShift`.
3. No `Focus` tag on the filter, and exactly **one** poll site, on the always-executed frame path.
4. The value lives in the config struct; the UI calls `StepZoom(dir) bool` / `ResetZoom() bool`.
5. Step `0.1`, rounded to whole percent **before** clamping; the band aliases the load-time band.
6. A refused step writes nothing; an accepted step writes at once and says so in the status line.
7. A clickable `%` readout is drawn always, not only after the first zoom.
8. The ceiling is **measured** against the smallest window, not chosen.
9. Anything cached in pixels is told the zoom changed.

### The chords

```go
// A printable key arrives under the name of the CHARACTER IT PRODUCES
// (app/internal/xkb), so Ctrl+Shift+"=" arrives as "+" and the unshifted Ctrl+"="
// as "="; on many layouts only one of the two is reachable. The numpad sends the
// same names. A filter spelled with the wrong name matches NOTHING, and a dead
// shortcut never looks wrong — hence the test that walks this list through the
// router, the route and the mapping.
var zoomKeys = []key.Filter{
	{Name: "=", Required: key.ModShortcut, Optional: key.ModShift},
	{Name: "+", Required: key.ModShortcut, Optional: key.ModShift},
	{Name: "-", Required: key.ModShortcut, Optional: key.ModShift},
	{Name: "_", Required: key.ModShortcut, Optional: key.ModShift},
	{Name: "0", Required: key.ModShortcut, Optional: key.ModShift},
}

// zoomFor is the whole mapping: which name means which step.
func zoomFor(n key.Name) (dir int, reset bool) {
	switch string(n) {
	case "=", "+":
		return +1, false
	case "-", "_":
		return -1, false
	case "0":
		return 0, true
	}
	return 0, false
}
```

`key.ModShortcut` is `ModCtrl` everywhere and `ModCommand` on darwin (`io/key/mod_darwin.go:7`). An
explicit `key.ModCtrl` (as in `autopad`) is a bug on macOS: `Cmd+=` is the zoom chord there and the
filter never matches it. Do not reach for `key.NameAdd` / `key.NameSubtract` / `key.NameEqual` — for
these keys the keyboard reports characters, not those constants.

### Polling it, and what a poll steals

```go
func handleShortcuts(gtx layout.Context, m *Model) {
	for _, f := range zoomKeys {
		ev, ok := gtx.Event(f) // registers the filter AND drains, every frame
		if !ok {
			continue
		}
		k, isKey := ev.(key.Event)
		if !isKey || k.State != key.Press { // only the going-down half
			continue
		}
		if dir, reset := zoomFor(k.Name); reset {
			m.ResetZoom()
		} else if dir != 0 {
			m.StepZoom(dir)
		}
	}
}
```

Three facts from `gioui.org@v0.10.1`, because the comments in the wild disagree about them:

- **a filter with no `Focus` matches whatever is focused** (`io/input/key.go`, `keyFilterMatch`),
  which is what makes the chord work with the caret in a search field. `widget.Editor` registers
  `Enter Return Z C V X A Delete Home End PageUp PageDown arrows` — never `= + - _ 0` — and an
  unmodified `=` typed into a field arrives as a `key.EditEvent`, not a `key.Event`, so nothing is
  stolen in either direction.
- **a `key.Event` is delivered once, to the first poller whose filter matches, and is then deleted
  from the queue** (`io/input/router.go:295-310`; the key path ignores the tag). Poll the chord in
  one place, and never behind a conditional that is false in the frame the key arrives — a poll
  inside "tab 2's" layout is a shortcut that only works on tab 2.
- **the same rule is a trap for the page keys**: a window-level poll of `Delete`/arrows is
  `Delete`/arrows the focused editor never sees. `zen-ufw` therefore gates its page keys on "no
  dialog open" and leaves the *zoom* ungated — a form too small to read is the reason to reach for
  it.

### Order inside the frame decides the latency

```go
case app.FrameEvent:
	handleShortcuts(gtx, m)                 // the chord lands here…
	gtx.Metric = zoomed(e.Metric, m.Zoom()) // …and is paid for HERE
	u.Layout(gtx)
	e.Frame(gtx.Ops)
```

Drain **before** taking the metric copy and the frame the key arrives in is the frame that shows the
new size, with no invalidation at all. Scale the metric first (as `zen-ufw` does, at the top of
`frame`) and the change is one frame late — then `u.w.Invalidate()` is what pays the difference.
Two more cases that need their own repaint:

- a **click** on a zoom control fires inside the button's own `Layout`, after the frame took its copy
  of the metric: `gtx.Execute(op.InvalidateCmd{})`.
- a change made **off the render goroutine** (a settings dialog, a controller event) uses
  `w.Invalidate()`, which is safe from any goroutine; `op.InvalidateCmd` is not.

Multiplying the `FrameEvent`'s metric before `app.NewContext` — rather than assigning `gtx.Metric`
afterwards — means anything holding the `FrameEvent` sees the zoomed value too.

### The number lives in the config

```go
func (c *Config) StepZoom(dir int) bool {
	if dir == 0 {
		return false
	}
	before := c.Zoom
	c.Zoom = clamp(roundPercent(c.Zoom+float64(dir)*ZoomStep), ZoomMin, ZoomMax)
	return c.Zoom != before
}

func roundPercent(v float64) float64 { return math.Round(v*100) / 100 }

// AtZoomEdge lets the caller answer a press that did nothing.
func (c *Config) AtZoomEdge(dir int) bool { /* >= max for dir > 0, <= min for dir < 0 */ }
```

- **Round before you clamp**, to whole percent. Ten steps from 1.0 must be exactly 2.0 — the drift
  `1.9999999999999996` goes straight into the JSON and comes back as a zoom the user did not ask for.
- **The band the key stops at is the band the file clamps to.** Alias the constants
  (`FontZoomMin = fontZoomMin`) so a hand-written `"zoom": 9` and a held-down `Ctrl+=` cannot
  disagree, and test it.
- **A refused press writes nothing.** A held key at the ceiling otherwise rewrites the file every
  repeat — and since `Save` regenerates the struct, it erases every unknown key every repeat.
- **Persist an accepted press at once**: no debounce, no exit-only save. A window that dies tomorrow
  still opens at the size it was left at.

### Say what happened, in the window

```go
func (m *Model) announceZoom() {
	m.status = StatusLine{Kind: StatusInfo, Text: "Text size " + m.cfg.Percent() +
		" (Ctrl+= larger, Ctrl+- smaller, Ctrl+0 the desktop size)" + m.saveSettings()}
}

func (m *Model) saveSettings() string {
	if err := config.Save(m.where, m.cfg); err != nil {
		return " — not saved: " + err.Error() // never report a saved setting that is not saved
	}
	return ""
}
```

Four answers, and a shortcut that gives none of them reads as broken:

- **at a step**: the new percent, plus the three chords — this is the discovery mechanism, so write
  the key names out; the user is not reading the source;
- **at the edge**: "text size 200% is as large as app goes (the limit is 200%) — Ctrl+0 back to the
  desktop size", gated on `AtZoomEdge` so an unrelated refusal is not misreported as the end of the
  band;
- **at the reset when already reset**: "the text is already the size the desktop asked for";
- **a failed write**: the error, kept. `announceZoom` returns early when the save failed, so an Error
  status is never overwritten by a success line — the portable folder may be read-only.

Draw a `%` readout in the toolbar **always**, at the live size, and make clicking it do what `Ctrl+0`
does: a control that only appears after the user found the shortcut teaches nothing.

### The band: measure the ceiling

`zen-def` ships 0.7–2.4, `autopad` 0.7–2.0, `zen-ufw` 0.6–1.6 — same step, different ends, and the
credible one says why: *the ceiling is the largest factor at which the header, the tab strip and the
status bar still fit the smallest window the app asks for, with two rows of content left over*. A
`Flex` whose `Rigid` children overflow gives the `Flexed` list **zero** height and pushes the status
bar out of the window: the app becomes unusable *because of* the accessibility feature.

```go
func TestZoomMaxFitsTheSmallestWindow(t *testing.T) {
	// lay out the chrome at ZoomMax in the app's MinSize, assert the list kept height
}
```

The floor is the other end: below it the status bar is a footnote nobody can read.

### What the zoom must NOT touch

- **Window geometry.** `w.Option(app.Size(unit.Dp(1040), unit.Dp(700)), app.MinSize(...))` is set
  once, outside the frame, through the platform's own unzoomed metric — so `Ctrl+=` grows the content
  inside a fixed window, which is what the user expects and what makes the ceiling measurable. A
  `window_size` key in the config is a startup hint; say so.
- **A second scale factor.** If the app also has a density/compact knob, its own `scale` field stays
  `1.0` and is *folded into the metric*, never multiplied separately — two multiplications on the same
  pixels is a zoom of 1.2 that paints 1.44. A test that fails any density preset which moves a text
  size or a scale keeps the two keys from fighting: density owns the rhythm, zoom owns the size.
- **Raw pixels of the window** (`gtx.Constraints.Max.X` for split-pane widths): the zoom changes what
  *fits* in a pane, not the pane's pixel width.

### What the zoom BREAKS, and must be told

- **A `layout.List`'s scroll position.** `Position.First` is an index (zoom-stable) but
  `Position.Offset` is **pixels** (`layout/list.go:74`), so a scrolled list keeps the old zoom's
  offset and jumps on a step. Scale it (`Offset = int(float64(Offset) * old/new)`) or reset it and
  let the index hold the place.
- **Any cache of measured sizes.** Key it on the metric, and on whatever the metric does not carry:

  ```go
  func stripSignature(roles []RoleEntry, met unit.Metric, d density) string {
  	return strconv.FormatFloat(float64(met.PxPerDp), 'g', -1, 32) + "/" +
  		strconv.FormatFloat(float64(met.PxPerSp), 'g', -1, 32) + "/" + d.name
  }
  ```

  A signature on the data alone keeps stale widths after a zoom; one on the metric alone keeps
  comfortable widths for a compact panel. Both failures are invisible — a row of chips that no longer
  fits.
- **Rasterised icons and glyphs sized in px.** Ask for the pixel size *through* the zoomed metric
  (`gtx.Dp(unit.Dp(iconRowDp))`) so the raster follows the zoom, and convert px back to dp by
  dividing by the **zoomed** `PxPerDp` — `unit.Sp(float32(px)*0.5/gtx.Metric.PxPerDp)` keeps a
  badge's letter proportional at every zoom.
- **Headless UI checks that click fixed coordinates.** A user zoom of 1.2 moves every click and lands
  it somewhere else *quietly*, which is worse than failing. Pin the zoom for those runs: write
  `{"theme":"light","zoom":1}` beside a **copy** of the binary, because the binary's own directory is
  the first candidate and a stray `config.json` left there by another run would outrank the pin.

### Tests worth their keep

- `zoomed` grows **both** units and preserves their ratio, from a base where they *differ*
  (`unit.Metric{PxPerDp: 1.6, PxPerSp: 2.0}` → `2.4, 3.0`), and is the identity at `k == 1` and
  `k <= 0`;
- **measured, not asserted**: the same label laid out at zoom 1 and zoom 2 is 1.9–2.1× as tall (and
  wider) — that is the test which proves the boxes grew with the glyphs;
- **the list, the route and the map agree**: walk `zoomKeys` through the handler and require every
  name to move the zoom and nothing else — a name the model acts on but the frame never asks for is a
  dead shortcut;
- **the modifiers are exactly right**: bare `=` must not zoom, `Ctrl+V`/`Ctrl+C` must not (paste is
  not a zoom), `Ctrl+Alt+=` must not (the desktop owns it). Matching rejects unlisted modifiers, so
  state the rule the same way in the filter and in the handler;
- **ten steps land on the ceiling exactly**, and the refused eleventh calls neither the save nor the
  announcer — assert with a `"marker": "keep me"` key in the fixture file that survives it;
- **the config band is the step band**, and **`ZoomMax` fits the minimum window** (above);
- **a zoom keypress leaves the rest of the file as the user typed it**: the patch rule, tested through
  the zoom path, because the zoom is the writer most likely to expand a patch.

### Anti-patterns

- **Scaling `material.Theme.TextSize`**, or editing the palette to make text bigger: the theme is
  colours, and the boxes stay behind.
- **`NewTheme()` per frame** to apply a zoom — see the theme anti-patterns above.
- **A `zoom` field in the widget structs**: the number lives in the config; the frame reads it once.
- **Catching the chord at the widget** (`op.KeyInput` on a tag, handled inside one widget): the
  zoom is a window-wide chord, so it belongs in one `gtx.Event` poll with a `Focus`-less filter.
  A widget-level handler only works while that widget has focus, which is the opposite case.
- **Saving the zoom only at window close** — see *Persist an accepted press at once*.
- **Registering only `+` and `-`** and calling it done: on a US layout the shift produces `+` from the
  `=` key, and `Ctrl+-` on the numpad arrives as `-`; the two-spelling list is what makes the chord
  work on every keyboard.

## WHY GIO OVER FYNE ?
This image showing absolute 0% CPU 

0% lower idle CPU Usage, Fyne will always use idle CPU Usage due to UI loop.