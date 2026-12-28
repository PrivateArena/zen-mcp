# Capture drivers

Every golden in the repo is produced by one of the drivers below. The `producing_command` column in `tests/golden/INDEX.json` records which one, per file.

## rules-capture harness — the workhorse (every PLAN-03…14 domain)

`scripts/rules-capture/run.sh`:
- Resolves the oracle: `$ZENVAL_GO_REPO` > `config.toml [oracle] go_repo`.
- Copies `*.go` + `go.mod.tmpl` into a scratch dir under `target/tmp/rules-capture-run-$$.XXXXXX` (ADR-12 scratch layout).
- Substitutes `@ORACLE@` into the go.mod as `replace zen-proxy => @ORACLE@`, runs `go mod tidy`, then `go run . -out tests/golden/<domain> -oracle $ORACLE -oracle-commit $ORACLE_COMMIT "$@"`.
- The oracle is consumed as a Go library only — zero edits (`run.sh` header).

`main.go` flag interface: `-out` (output dir), `-patterns`, `-easylist`, `-easyprivacy`, `-requests`, `-only <step>`, `-resources` (P04b classes), `-oracle`, `-oracle-commit`.

`-only` steps already registered: hostile, modifiers, classes, response, second, cname, cosmetic, cosmetic-store, rewrite, liststore, dpi, proxypool, recorder, attribution, rotation, leech, accel, media, transform. Each maps to a `writeX(out, …)` function living in its own file (`rotation.go`, `leech.go`, `accel.go`, `media.go`, `transform.go`, …) — the template for a new step.

`scripts/rules-capture/patch-index.py` — this harness's accounting writer: rewrites the INDEX `producing_command` line-wise for its own `DRIVER_FILES` set only, and owns the PROVENANCE `captures[]` entries of its domains (scope text + `go_commit` read from the golden's own `oracle_commit` field).

`scripts/rules-capture/probes-superseded/` — archived throwaway Go probe modules (e.g. `/tmp/p14b-probe`) kept unchanged so scenario provenance survives a `/tmp` wipe. They are NOT build inputs.

## Determinism recipe (pinning Go's global math/rand)

From `rotation.go` (the "proxypool recipe", also noted in `golden-index.py`): the driver **re-execs itself** with `GODEBUG=randautoseed=0,randseednop=0` and calls `rand.Seed(1)` at the top of each scenario, so Go's GLOBAL `math/rand` draws are reproducible across runs. Copy this pattern whenever the captured code path touches randomness.

## scripts/golden-capture.sh — PLAN-02 domains + accounting governance

- Runs oracle-side exporters: `ZENVAL_GOLDEN_OUT=$GOLDEN ZENVAL_GOLDEN_DOMAINS=$d go test <pkgs> -run 'TestGoldenExport' -count=1 -timeout 30m` for domains `rules-corpus, rules-parser, token, trie, cache, dns` (default DOMAINS list).
- Flags: `--pin`, `--domains d1,d2`, `--finalize-only`, `--no-finalize`.
- Accounting immutability (review finding C): the oracle finalize (`TestGoldenIndex`) re-hashes and RE-ATTRIBUTES every domain, and its frozen `domainTable` does not know newer domains (cert, proxy-e2e, …) — a run of it FAILS *after* rewriting all accounting. The script therefore refuses the oracle finalize when the corpus contains unknown domains and runs the repo-side writers instead (`golden-index.py --captured <d>` + `patch-index.py`).
- Passes `ENGINE_BASELINE=bd96e52...` to the oracle finalize; guards `git -C "$GO_REPO" diff --name-only <baseline>...HEAD` so the oracle shows only `*_test.go`/exporter changes.

## Input pinning (machine-path independence)

- Go exporters resolve inputs in this order: `$ZEN_ABR_DATA` override > pinned copies under `tests/golden/rules-corpus/inputs/` (extracted to a `/tmp/zenval-golden-input-cache/<key>` cache) > legacy `/tmp/abr/data`.
- One-time `--pin` re-creates the pinned `.gz` inputs from `$ABR_DATA` with `gzip -9 -n` (no name/mtime → reproducible) and writes `inputs/PINNING.json` (raw + gz sha256).
- Enforcement: `cargo test -p zenval-rules --test pinned_inputs` re-hashes the pinned bytes AND source-asserts that no zenval-rules `.rs` resolves `/tmp/abr/data` or the scratch-cache path. A `/tmp` wipe must never break the digest claim.

## Standalone drivers (same pattern, their own dirs)

- `scripts/dns-capture/run.sh` + `main.go` — the real Go `dns_client` resolver raced against **loopback mock UDP/DoT/DoH servers** with fixed synthetic answers/TTLs; ports scrubbed to the token `MOCK`; NO internet. Ends with its own `patch-index.py` then `cargo xtask golden`.
- `scripts/cert-capture/run.sh` + `main.go` — leaf issuance through the oracle's own `DefaultProfiles` + stdlib `crypto/x509.CreateCertificate`, with exactly THREE determinism substitutions: `time.Now()` → fixed clock, random serial → SHA-256-derived per (profile, host), random pool-key index → `SHA-256(seed|profile|host) mod n`. Everything else is Go's real bytes. The throwaway CA key lives in the Rust repo (`crates/zenval-cert/tests/fixtures/throwaway_ca_key.pem`).
- `scripts/e2e-parity.sh --record` — the proxy-e2e domain: runs the Go binary (built read-only from the oracle) and the Rust daemon side-by-side, scrubs ephemeral ports to tokens, writes `tests/golden/proxy-e2e/parity-report.json`, accounted via `scripts/e2e-parity/finalize.py`. A plain (non-`--record`) gate run never touches `tests/golden`.
- `scripts/spike-corpus.sh` — PLAN-01 impersonation corpus + echo-diff (`--skip-live`; live echo endpoint `$ZENVAL_ECHO_URL`, default `https://tls.peet.ws/api/all`).
- `scripts/rules-capture/gen_media_inputs.py` — committed PYTHON generator for the media R-series fixtures (byte-identical to the Rust unit vectors; PNG CRCs via `zlib.crc32`).
- Env-gated Rust-side generators for fixture inputs, recorded as `FILE_COMMAND` entries in `golden-index.py`, e.g. `ZENVAL_GEN_WEBP=1 cargo test -p zenval-rules --test golden_p14i_transform --release -- gen_vp8l_input`.
- `scripts/h2-capture/server.py` — local h2 server for the `#[ignore]`d transport wire-capture tests; not a golden producer.

## Registration mechanics (what "accounting" means)

- `tests/golden/INDEX.json` `files[]` — one entry per golden file: `{path, sha256, bytes, domain, producing_command}`. Written by the oracle `TestGoldenIndex` for its frozen domains, otherwise by `scripts/golden-index.py --captured <domain>`. A domain missing from `DOMAIN_DEFAULT_COMMAND` makes `golden-index.py` exit with an error naming the two places to edit — that is the enforced registration path for a new domain.
- `tests/golden/PROVENANCE.json` `captures[]` — one entry per domain: `{domain, go_commit, producing_command, scope}`. The `scope` is a long prose contract of what was pinned, which exported APIs were used, which residue is named as EXPORT LIMIT, and which replay test consumes it.
- Vendored/generated inputs attribute through `producing_command` honesty (`--pin`, `gen_media_inputs.py`, the env-gated generator). Third-party CODE carries crate-level `ATTRIBUTION.md`, not golden accounting. Note: `tests/golden/attribution/` is the PLAN-10 rule-attribution domain (which rule won per request), not licensing.
