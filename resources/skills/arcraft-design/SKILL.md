---
name: arcraft-design
description: >
  PhotoCraft-proven architecture for Rust GUI apps: egui/eframe desktop shell, same code on WebAssembly,
  and an MCP automation server, all driven by one engine command registry. Use when building or extending a
  Rust GUI project (egui, eframe, panels, docking, wasm web build, MCP/CLI automation server) — e.g.
  zen-valkyrie-rs, zen-midi-rs — when adding a panel, command, theme token, web target, or agent surface.
framework: "zen-mcp"
trigger: egui frontend, rust gui, mcp server for app, wasm desktop
---

# arcraft-design

Command-first GUI: **every user action is an engine command**, so the GUI, the CLI and the MCP server are three heads on one body. A panel that dispatches a command id instead of touching state is what makes automation free. Copy this doctrine first; the egui/wasm/MCP details below all fall out of it.

Source: clone of https://github.com/storytold/photocraft (surveyed 2026-12; `/tmp/photocraft`). Evidence locators are `path:line` in that repo.

## Doctrine (all branches need this)

1. **One command registry.** `CommandSpec {id, label, menu, shortcut, params, enabled, run, journal}` installed once; registry order = menu order = palette order (`crates/engine-core/src/registry.rs:16`, `crates/engine/src/install.rs:19`). UI shell commands (window, panels — no document change) are *data in the engine crate* (`shell_commands.rs:9 SHELL_COMMANDS: &[(id, label, menu path, shortcut)]`) so headless sees every bindable command too.
2. **Panels dispatch, never mutate.** A panel calls `app.run(id, params)` → interceptor chain (first `Some` wins, `menus/invoke.rs:519`) → `Session::execute`. No panel writes engine state directly; the macOS native menu, keyboard shortcuts, CLI and MCP all fire the *same* ids ("the menu has no command path of its own", `menus/native_menu.rs:1`).
3. **Parity ledger.** Keep a hand-marked table `(id, headless yes|no|partial, reach window|os|engine-gap, why)` (`menus/parity.rs:13 HEADLESS`), a codegen command that writes a checklist doc, and a test pinning a floor count. `yes` only when the id exists in the registry the CLI/MCP load. This makes "every feature works without the GUI" a *checked* claim, not a slogan.
4. **Never fake success.** Unsupported/partial behaviour is reported as such in GUI notices and in CLI/MCP results (`AGENTS.md` rule 15).
5. **Workspace layout:** `engine` (session + command registry) | `ui-base` (translations + menu tree data, no app state) | `ui-egui` (the egui shell) | `automation` (MCP server) | `apps/{desktop, cli, web}`. A layer-check xtask (`cargo xtask layers`) enforces the dependency direction.

## Branches

- Building the egui shell — panels, theme tokens, i18n, layout rules, persistence, repaint, tests → [references/egui-shell.md](references/egui-shell.md)
- Web target — same code on wasm32, storage/files/threads/GPU substitutions, size budget → [references/web-wasm.md](references/web-wasm.md)
- MCP + control server — headless/bridge/live backends, tool surface, sandboxing, budgets → [references/mcp-server.md](references/mcp-server.md)

## Applying to a new project (zen-valkyrie-rs, zen-midi-rs)

1. Start from doctrine §1–2: define `CommandSpec`, the registry, and `app.run` before any panel exists. First PR = one real command dispatched by a button and by `<app>-cli`.
2. Add the parity ledger §3 on day one; retrofitting it is the expensive part.
3. Keep `ui-base` (strings + menu/track data) and the engine wasm-clean from the start — retrofitting `cfg(target_arch = "wasm32")` holes into threaded code is much harder. Wire `cargo check --target wasm32-unknown-unknown` into CI as a lint gate (`xtask/src/main.rs:260 cmd_wasm`).
4. Put automation last, not first: with §1–2 done, the MCP server is a thin adapter (see mcp-server.md), not a parallel API.
