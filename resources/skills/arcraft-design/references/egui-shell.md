# egui shell — ui-base + ui-egui

## Crate split

- `crates/ui-base/src`: `tl!` translation macro + `i18n` module + `menu_catalog.rs` (the menu tree as pure data; "makes the menu item live", `AGENTS.md`). English string *is* the key; feature PRs add English only, translations come from a separate repo. `ui-egui` re-exports both.
- `crates/ui-egui/src`: the shell. Top level: `app.rs` (`PhotocraftApp`), `app/` (frame phases), `panels/` (~90 modules + `registry.rs`), `menus/`, `tools/` (~60 UI modules — tool *state machines* live engine-side, UI holds overlays/task bars), `dialogs/`, `state/`, `input/`, `canvas/`, plus `theme.rs`, `dock.rs`, `control/`.
- `#![deny(clippy::unwrap_used, expect_used, panic, unimplemented, todo)]` on UI crates; workspace `unsafe_code = "forbid"`.

## Frame loop

Two phases per frame in `app/frame.rs`: `logic_frame` then `ui_frame`. Language set at top of both (`i18n::set_current`, frame.rs:68,194) so language can change mid-session. No global animation ticker: easing lives in view state (`request_zoom_animation`), polls use `ctx.request_repaint_after` (e.g. system-theme poll 400 ms), `min_frame_ms` sleep cap keeps idle CPUs quiet (frame.rs:32-42), fps EMA from `ctx.input(|i| i.time)`. Heavy regions use version-keyed memo replay (`panels/region_versions.rs:1` — each panel body keyed by a hash of the data it shows; unchanged + no input → replay last layout instead of re-laying-out).

## Theme tokens

- "Colours, sizes and fonts come from theme tokens" — read with `Tokens::get(ctx)`; **never hard-code a colour in a widget** (`docs/ui-design.md` Rules).
- Size system: 4 px base unit, control height 24, panel inset 12, row gap 8, dialog pad 16 — every number is a token (`docs/ui-design.md` layout table).
- Multiple full themes (13 in PhotoCraft: Pro/Studio/Classic/Adwaita/Breeze/Solarized/Soft...); light+dark card picker, "Sync with system" reads the desktop portal and *listens for its signal — no polling* (`docs/ui-design.md` Themes).
- Contrast is tested: every text colour holds 4.5:1 on every surface including hover/pressed states (`theme.rs` tests).
- `theme::install_runtime(ctx)` installs fonts+theme on a `Context`; call before first frame.

## Layout rules (panels vs dialogs)

- Panels use the **inspector scheme** (labels no colon, controls fill the row); dialogs the **form scheme** (right-aligned label column with colons, `FooterBar` OK/Cancel bottom-right, equal-width buttons ≥84 px).
- One label column per section (`FieldGroup` widens all labels to the max). Controls fill the row; in a panel nothing picks its own width except fixed-size swatches/icon toggles.
- Toggles are 24×24 icon toggles with tooltip + translated accessible name; text buttons only for "opens something" with no icon. Facts are muted text lines, not disabled fields. Disabled controls keep their place and size so layout never jumps.
- Icons: Lucide SVGs, embedded via a generated `include_bytes!` table, tinted at runtime from tokens, named semantically (`grid_small`, not a path). Missing glyph → draw with painter or use an icon; "never ship missing-glyph boxes".

## Accessibility (AccessKit)

`AGENTS.md` rule 21 + `ACCESSIBILITY.md`: keyboard works with no trap; focus moves via `request_focus`, not just a painted highlight; every control exposes role + translated name *starting with its visible label* + state + editable; focus-away changes announced through a live region; colour never the only signal; text 4.5:1, controls 3:1. **With each `ui.screenshot` also read the accessibility tree.** Known gap to plan around: eframe-web does not forward AccessKit to the browser — web builds document no screen-reader support; the CLI/MCP is the accessible fallback.

## Persistence tiers

- `UiState` — serde struct of durable app state; `#[serde(skip)]` transient fields; `#[serde(default, skip_deserializing)]` for automation-visible-never-restored values (`state.rs:409`).
- Dock/workspace layout — JSON snapshot into prefs (`dock.rs:14`); window geometry + egui memory in eframe's `ui.ron`, sanitized/migrated *before* load (`apps/photocraft/src/ui_state.rs:1`).
- Dialog last-values — `remembered` settings section per dialog key.
- Cross-frame scratch — `ctx.data()` temp inserts, never a static.

## Testing

- `egui_kittest::Harness::builder().build_eframe(...)` drives the *real* app headlessly: seed a session (`session.execute("file.new", ...)`), `run_steps(4)`, invoke commands via `menus::invoke`, assert on state/menu rows/toolkit nodes — behaviour, never pixels (`crates/ui-egui/src/agent_panel_tests.rs:12-40`).
- Co-located test files: `#[cfg(test)] #[path = "agent_panel_tests.rs"] mod tests;` at the bottom of each module — keeps module files about the feature only.
- One integration binary per crate: `tests/it/main.rs` with one file per feature; shares src helpers via `#[path = "../../src/..."]`.
- Test-only hooks in prod code: thread-local `DISPATCHED` command log (`invoke.rs:948`), `framework.test_body`, `cfg(test)` window stubs — assert *what fired*, not what was drawn.
- Release regression: Python scenarios drive the **packaged app over the control channel** (`tests/regression/`) — no UI toolkit in the test stack.
- Test rules (`AGENTS.md` 27-29): a test earns its place by guarding a behaviour a plausible change breaks; assert relations, not chosen constants; a bug fix adds a test that fails without it.
