# Web target — same egui app on wasm32

The web build is the desktop `PhotocraftApp` compiled to WebAssembly — no second frontend, no JS app code ("no handwritten JavaScript, no Tauri/Electron/webview", `AGENTS.md` rule 11). Handwritten JS in the page: zero — even the loading/stalled UI is CSS + a hidden div Rust reveals on panic (`apps/photocraft-web/index.html`, asserted by tests in `src/main.rs:60-86`).

## Keeping shared code wasm-clean

- The one cfg: `#[cfg(target_arch = "wasm32")]` / `#[cfg(not(...))]` — no custom `cfg(web)` alias, hundreds of honest sites. Runtime checks use `cfg!(...)`.
- A CI gate `cargo check --target wasm32-unknown-unknown` over every layer crate (`xtask/src/main.rs:239-260 wasm_set`) — shared code breaks for web in review, not in release.
- Substitutions the cfgs implement:
  - rayon parallel → sequential chunk maps (`crates/algo/src/par.rs`).
  - worker-thread jobs → **cooperative stepped jobs** polled each frame on the UI thread with a ~8 ms budget (`engine-core/src/jobs.rs:193-205`); no `std::thread` at all on wasm; state in `Rc/Cell/RefCell`.
  - disk scratch → off; system fonts → off; blocking GPU readback → off (`crates/gpu/src/lib.rs:138 cfg(not(wasm32))`).
  - WebGPU errors arrive *asynchronously* on wasm: skip sync `first_error` capture, no `device.poll(Wait)` per submit, pipelines built lazily ("creation is assumed to have worked", `crates/gpu/paging.rs:113`, `setup.rs:76`, `batch.rs:221`).
  - egui's 8192-px texture cap replaced with real adapter limits; `downlevel_webgl2_defaults()` when backend is GL; documents larger than `max_texture_dimension_2d` split into texture tiles (`ui-egui/src/canvas/gpu_canvas/setup.rs:65`, `gpu_canvas.rs:220-236`).

## Bootstrap (`apps/photocraft-web/src/web.rs:58`)

`WebLogger` → `spawn_local` → get canvas by id → `WebOptions` → patch `wgpu_setup` with adapter limits → hydrate storage *before* building the app → `WebRunner::start` with a `WebShell` wrapping the shared app. URL flags as escape hatches: `?webgl`, `?cpu`, `?free-mb=N` (memory simulation for OOM testing, web.rs:69).

## Web substitutions for native capabilities

| Need | Native | Web |
|---|---|---|
| Preferences | settings file | `localStorage` (`web.rs:692`) |
| Presets/library | app dir | IndexedDB behind a **synchronous Send-safe bridge** — "no browser handles cross the engine's Send boundary": engine writes to a staged batch, shell `spawn_local`s the IDB write, wakes via `request_repaint` (`src/preset_bridge.rs:1`, `indexed_presets.rs`, `web.rs:464`) |
| File open | path | `rfd` returns **contents, not paths** (`FileDialogAnswer::Contents`); folder pick → `None` (`web.rs:625`) |
| File save | path | blob download: `URL.createObjectURL` + temp `<a download>` + revoke after 10 s; `write_unconfirmed: true` (`web.rs:660-760`) |
| Drag-drop | raw input has paths | `raw_input_hook` steals `dropped_files` before eframe consumes them, then `bytes_async` into the inbox (`web.rs:505-570`) |
| Fonts | system + embedded | embed only the UI fonts (deflated; egui `default_fonts` off), serve the rest on demand from a `manifest.txt` with SRI integrity (`web.rs:44,397-540`) |
| Tablet | winit events | Pointer Events pressure/tilt/twist → same `stylus::StylusFeed` (`web.rs:214`) |
| Ctrl-F clash | — | capture-phase keydown + `should_stop_propagation` intercepts browser find (`web.rs:164`) |
| Leaving with unsaved work | — | `beforeunload` guard (`web.rs:302`) |
| Crash | log | static "stopped" page + OOM-vs-internal classification (`diagnostics.rs`) |

## Size budget is a product feature

- `[profile.wasm-release]`: `opt-level = "z"`, **thin** LTO (fat needs ~21 GB link RAM), 16 codegen units, per-crate overrides (`"s"` for codecs, `"z"` for naga/serde_json/egui) — root `Cargo.toml:352-397`. `wasm-opt -z --converge`, weak refs, trunk with `public_url = "./"` (works under any prefix/iframe).
- Static hosts cap one file (Cloudflare 25 MiB) → a **boot crate** (~120 KB) fetches `parts.txt` (marker-validated, path-escaping rejected), pipes gzipped ≤20 MiB parts through `DecompressionStream` (hand-declared `wasm_bindgen` bindings), sniffs `\x1f\x8b` vs `\0asm` for servers that pre-inflate, then stream-compiles via the glue's `start_app(module)` — `apps/photocraft-web-boot/src/main.rs`. Packaging script *fails the build* if any file exceeds 24 MiB and checks no root-absolute URLs ship (`packaging/web/package.sh`).

## Operational

- Serve: correct `application/wasm` MIME, immutable cache for hashed wasm/js, `no-cache` for index, no SPA fallback (`packaging/web/nginx.conf`, `_headers`).
- Web never embeds the full font suite (would breach the size gate) — served fonts only (`docs/development.md:182`).
- No sockets → no control server/MCP on web; browser-side automation goes through CDP against headless Chrome with `--enable-unsafe-webgpu` (`docs/development.md:754`).
- OOM story in three layers: admission gate (`headroom::ensure` + `memory_gate`), warn within 512 MiB of the ~4 GiB ceiling, trap page as backstop.
