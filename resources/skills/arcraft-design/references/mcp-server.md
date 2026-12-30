# MCP + control server — crates/automation

## Shape

Official **rmcp** SDK (`server.rs:11`, `#[tool_router]`, `ServerHandler`), stdio JSON-lines transport with a bounded-line reader (`server/transport.rs`, `MAX_REQUEST_BYTES = 1 MiB` before any byte reaches rmcp). Hand-rolled JSON-lines exists only for the *control protocol*, not for MCP.

One server type, three backends (`server.rs:29 Backend`):

| Backend | What it drives | Tool surface |
|---|---|---|
| `Headless` | in-process engine `Session`, no window ever opens (`headless.rs:39`) | strips all `ui_*` tools + `control_call` (`server.rs:719 retain`) |
| `Bridge` | the open desktop app over loopback TCP control channel (`bridge.rs:1`) | `ui_*` available; the 5 scoped file tools reply "use headless" |
| `Live` | per-call: resolves the desktop app via its connection file, else falls back headless and *stays* headless (`live.rs:1`) | emits `notifications/tools/list_changed` when the catalog flips |

This is the pattern: **the agent talks to the running app when there is one, and to a headless engine when there isn't — same tool ids either way.**

## Tool design

- snake_case names — "dots are not valid in every client's tool-name grammar" (`server.rs:1`). Prefix by domain: `doc_*`, `command_*`, `jobs_*`, `ui_*`, `session_*`.
- The generic pair does most work: `command_list` (registry entries filtered through the path/command authorizer, so the catalog only shows what automation may run) + `command_run` + `command_batch`. Because of doctrine §1, a new app feature is *already* an MCP tool — you only add a named tool when it needs special I/O (`doc_open`, `render_preview`, `ui_screenshot`).
- Every schema strict: `additionalProperties:false`; unknown arg rejected `-32602` **naming the offending key** (`server/conventions.rs`, `server.rs:722`). Param docs live in the registry's human-readable `params` string, surfaced by `command_list`.
- Tool annotations (read-only / destructive / idempotent) + `ttlMs` + `cacheScope` on `tools/list` (`server/conventions.rs:31-79`). Resources too: `app://document`, `app://document/{i}`, `app://commands`.
- Progress forwarded as `notifications/progress` ≤10/s strictly increasing; client cancellation cancels the engine job (`server/progress.rs`). Cancelled batches return `partialResult`.
- Stable machine errors: small enum (`AutomationErrorCode`: `unknown_command, command_disabled, no_document, invalid_parameters, path_not_authorized, file_not_found, cancelled, budget_exceeded, internal_error`) attached as `error.data.code` + `structuredContent.code` (`error_code.rs`, `engine-core/src/error.rs:7`). Two timeout flavors distinguished: "not run" vs "no reply in 60s".

## Security model (`AGENTS.md` rule 18, `docs/mcp.md`)

- `mcp` refuses to start without `--automation-read-root` (repeatable, ordered) **and** `--automation-write-root`; all file access goes through an `AuthorizedWorkspace` held-directory-capability sandbox (`workspace.rs:35+`); absolute paths must be under a granted root; no fallback between read/write roots.
- Write root overwrite policy by *content*: only document/image extensions or image bytes may replace a file — `src/main.rs`, `.env` refused (`docs/mcp.md:131`).
- Commands that take ambient filesystem paths are **denied for automation** rather than sandboxed (`workspace.rs:860-930 authorize_engine_command`), including `prefs.set` that could grant ambient paths.
- Budgets bound outputs, fail rather than silently downscale: 8 MiB reply / 5 MiB PNG / 2048 preview side / 256 batch steps (`budgets.rs:13`, `security.rs:15-27`). Oversized reply → small error naming the request id, "operation may have completed".
- Loopback-only TCP for the control channel; 256-bit tokens, 0600 token files, constant-time compare, 16-connection limiter (`security.rs`).

## Control protocol (the app's TCP side)

`photocraft --control <port>` runs a loopback JSON-lines server: `engine.execute`, `engine.commands`, `ui.inspect`, `ui.set`, `ui.menu.invoke`, `ui.click/move/key/type` (synthetic input rejects unknown fields *before* acting), `ui.screenshot`, `ui.resize`, `app.open`, `app.save`, `jobs.list/cancel` (`docs/control-protocol.md:98-211`). Auth = **challenge-only** HMAC-SHA256 over labelled nonces (`"photocraft-control-v1 server|client"`); raw token in a frame is refused (`security.rs:122`); connects to the literal loopback IP, never name-resolved (`bridge.rs:8`). One persistent connection; write calls never resent after transport failure, read-only ones retry once (`bridge.rs:92`).

MCP bridge mode maps onto it explicitly: `command_run → engine.execute {wait:false}` + `jobs.list` polling, `render_preview → ui.screenshot`, `doc_open → app.open` (`docs/control-protocol.md:495-560`).

## Agent entry points

- `cli mcp --headless --automation-read-root X --automation-write-root X` — stdio server, agent tool starts it (`docs/mcp.md:14`). This is the config snippet to hand any agent tool.
- In-app AI panel: a consent switch, not a port number (`agent_panel.rs`); the panel runs an rmcp **client** against its own process's bridge, filtered to its own pid (`in_app.rs:52`), so "the agent in the window" and "the agent outside" see identical tools, consent and folders. Panel off = running turn stops mid-flight (`agent_panel.rs:74`).
- Desktop app exposes automation only behind an explicit flag; web build exposes none (browsers cannot listen on sockets) — automation is native-only by design.

## Wiring notes

- tokio multi-thread runtime just for `serve_stdio` (`apps/photocraft-cli/src/automation.rs:238`).
- GPU in headless: lazy wgpu `BandRenderer` behind a cargo feature, health/adapter introspection, staging-byte cap (`gpu.rs`).
- Progress/inspect strings and error text are translated like GUI text — the agent reads what the user reads.
