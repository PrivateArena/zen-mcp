---
name: golden-recording
description: Record golden fixtures from the Go oracle and replay them against the Rust port. Use when capturing new goldens, adding a golden domain, resolving golden drift, or writing a replay test in zen-valkyrie-rs.
framework: "rust"
---

# Golden Recording

Doctrine: the Rust code is correct when the goldens replay exactly — nothing under `tests/golden/` is hand-written (`tests/golden/README.md`). The order of operations is always **capture → port → replay**.

Modesty rule: a golden pins only what Go's **exported APIs output**, and only the scenarios a replay test consumes. What no exported API can reach is named as RESIDUE (EXPORT LIMIT) in the PROVENANCE scope text — Go internals are never simulated into a fixture.

All paths below are relative to the zen-valkyrie-rs repo root (the workspace this skill is deployed into).

## Prerequisites

- Oracle repo: path from `config.toml [oracle] go_repo` (override: `$ZENVAL_GO_REPO`). It is a read-only behavioral oracle — consume it as a Go library (`replace zen-proxy => <oracle>`) or through the exporters committed on its `zenval-golden-exporter` branch.
- The oracle HEAD should match the 40-hex `go_commit` pinned in `tests/golden/INDEX.json`.
- Go toolchain on PATH (scratch modules require go ≥ 1.25).
- Pinned corpus inputs present: `tests/golden/rules-corpus/inputs/*.gz` + `PINNING.json` (one-time: `bash scripts/golden-capture.sh --pin`).
- Driver inventory and the determinism recipe: [capture-drivers.md](capture-drivers.md).

## Procedure — capture a new domain

The workhorse is the `scripts/rules-capture/` harness. Worked example from the landed record: the `rotation` domain (PLAN-14 P14i).

1. **Write the capture step.** Create `scripts/rules-capture/<domain>.go` driving ONLY exported oracle APIs and emitting deterministic JSON: every array sorted, fixed field order via Go struct types, no timestamps, no absolute paths. Silence the engine logger (`log.SetOutput(io.Discard)`). Pin randomness with the re-exec recipe in [capture-drivers.md](capture-drivers.md).
   Done when: `bash scripts/rules-capture/run.sh -only <domain>` writes `tests/golden/<domain>/<concern>.json`.

2. **Register the step** in three places:
   - the `-only` whitelist and dispatch `case` in `scripts/rules-capture/main.go`;
   - `DOMAIN_DEFAULT_COMMAND[domain]` in `scripts/golden-index.py`;
   - the domain's PROVENANCE `captures[]` entry (scope prose + `go_commit`) in `scripts/rules-capture/patch-index.py`.
   Done when: `python3 scripts/golden-index.py --captured <domain>` runs without the "add it to DOMAIN_DEFAULT_COMMAND" error.

3. **Prove determinism** — capture twice and compare:

       bash scripts/rules-capture/run.sh -only <domain>
       cp tests/golden/<domain>/scenarios.json /tmp/a.json
       bash scripts/rules-capture/run.sh -only <domain>
       cmp /tmp/a.json tests/golden/<domain>/scenarios.json

   Done when: `cmp` is silent.

4. **Write the accounting** (repo-side writers only — never the oracle finalize):

       python3 scripts/golden-index.py --captured <domain>
       python3 scripts/rules-capture/patch-index.py
       cargo xtask golden

   Done when: `cargo xtask golden` exits 0.

5. **Run the mandatory guard** — prove your run re-attributed nothing outside its own domains:

       cargo xtask golden --against HEAD --captured <domain>

   Done when: exit 0.

6. **Write the replay test and go green.** See [replay-tests.md](replay-tests.md). Then `cargo xtask ci`, committing goldens and accounting TOGETHER — the ci golden-vs-HEAD step fails by design while accounting is still uncommitted.

## Format conventions

- One domain = one directory `tests/golden/<domain>/`, one file per concern (e.g. `dpi/{clienthello,sockopt-table,strategy-decisions}.json`), pretty-printed JSON.
- Large streams: one JSON object per line, gzipped (`attribution/attribution.jsonl.gz`).
- Binary payloads: lowercase-hex string fields named `*_hex`; for big pixel/byte blobs a sha256 pin (`sha_pixels`, `sha_full`). Base64 is not used.
- Whole-file inputs (images, corpora) are committed raw or `.gz` under `<domain>/inputs/`.
- Nondeterminism is **scrubbed to tokens, never removed**: ports → `MOCK`, ephemeral ids masked, `captured_at` kept at DATE granularity so two same-day runs stay byte-identical.
- Size discipline: no golden exceeds 50 MB; real-world heavy data (e.g. the 259 MB pool CSV) lives in an `#[ignore]`d test, not in a golden.

## Drift and failure

| Symptom | Meaning | Action |
|---|---|---|
| `xtask golden` reports sha/size drift | A golden was edited or regenerated outside its recorded `producing_command` | Re-run the recorded `producing_command`; the file itself stays untouched |
| Replay assertion fails but sha256 is fine | The Rust port diverged | Fix the Rust — the golden is the contract |
| `--against HEAD` reports "RE-ATTRIBUTED" | Your capture rewrote accounting for a domain it did not own | Revert the accounting; capture only via the repo-side writer that owns your domain |
| Deliberate re-capture (oracle moved) | Legitimate only through the full procedure | Update `go_commit`, re-run steps 3–5, commit accounting with the goldens |

`cargo xtask golden` fails when: an INDEX-listed file's sha256/bytes drifted or vanished; a file on disk is unaccounted in INDEX; INDEX self-bookkeeping (total_files/total_bytes/domains) disagrees; PROVENANCE lost a 40-hex `go_commit` at top level or in any `captures[]` entry. An empty corpus is OK (pre-capture state).

## Guardrails

1. Never hand-edit a file under `tests/golden/` to make a test pass — regenerate only through the recorded `producing_command`.
2. Never edit the oracle; check `git -C "$GO_REPO" diff --name-only <baseline>..HEAD` lists only exporter/test files.
3. The oracle finalize (`TestGoldenIndex`) re-hashes and re-attributes the WHOLE corpus and its frozen domain table does not know newer domains — `golden-capture.sh` refuses it when unknown domains exist; use the repo-side writers.
4. The `--against HEAD --captured <domains>` guard after every capture is mandatory.
5. Any capture or port change must leave the decision digest `8aadaa75e108a443` unchanged — re-proven by `cargo test -p zenval-rules --release digest_parity`.
6. Live-network / root-privileged evidence goes into `#[ignore]`d tests carrying the exact re-run command in the reason string, never into goldens.
7. Dry runs: `ZENVAL_GOLDEN_OUT=<dir>` redirects the whole capture tree out of the repo (the sha gate then still checks the COMMITTED tree); `--no-finalize` writes no accounting — inspect bytes first.

## Reference

- [capture-drivers.md](capture-drivers.md) — harness interface, every standalone driver, determinism recipe, input pinning.
- [replay-tests.md](replay-tests.md) — replay-test placement, assertion classes, debug/release gating, `#[ignore]` policy.
