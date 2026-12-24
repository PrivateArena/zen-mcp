# Porting from Go — mechanics and traps

Go-specific companion to [SKILL.md](SKILL.md). The process lives there; this file holds how to drive a
Go oracle without touching it, how to make Go captures deterministic, and the Go semantics that broke
parity in the ported system. Every row was proven the hard way; each cites where it showed up.

## Driving the Go oracle — zero edits

Two capture styles, both keeping the oracle repo byte-clean (`git status --porcelain` empty before and after):

- **Scratch-module library driver (preferred).** A throwaway Go module assembled inside the Rust repo
  (`scripts/<domain>-capture/run.sh` builds it under `target/tmp/<prefix>-<pid>-<seq>` from a `go.mod.tmpl`)
  whose only magic is `replace <oracle-module> => @ORACLE@`, with `@ORACLE@` substituted by `sed` from
  config (`config.toml [oracle] go_repo`, env override). The driver imports the oracle as a library and
  calls its exported API; it passes `-oracle`/`-oracle-commit` flags so provenance lands inside the emitted JSON.
- **Exporter branch.** A branch of the oracle adding only `*_test.go` files plus one helper package on
  top of the pinned baseline commit, invoked by `go test ./... -run TestGoldenExport`. Verify the branch
  diff lists only test/exporter files.

Read what Go **stored**, not only what it returned: capture drivers use read-only `reflect` on
unexported fields (e.g. `pendingRules`) to extract canonical stored forms the public API never surfaces.
Give the driver `-only <domain>` flags so a node re-captures one corpus without touching the others, and
per-domain `patch-index.py` writers that rewrite only their own accounting lines (no re-serialization).
Pin gzip reproducibility: `gzip -9 -n` (no embedded name/mtime), raw + gz sha256 in a manifest.

## Go capture determinism

- **Map iteration is random.** Constrain outputs to a deterministic subset (e.g. ≤1-key JSON maps) or
  sort before compare; a Go `Marshal` of a multi-key map is captured logically, never byte-for-byte.
- **Random identifiers** (scramble-style generators, nonces, crypto/rand bytes): replace with a sentinel
  (`@@R@@`, `MOCK`) and byte-verify the surrounding templates instead.
- **Clocks**: the oracle's `time.Now` paths run under fixed timestamps or synthetic stand-ins
  (deterministic serials/keys for certificates).
- **Ports**: scrub `127.0.0.1:<ephemeral>` to a token.
- The whole corpus gate remains "two consecutive runs are byte-identical" (`cmp`).

## The traps that broke parity

| Trap | What actually differs | Port rule |
|---|---|---|
| Integer overflow | Go wraps at every width, always. Rust panics in debug, wraps in release. A real one: `int16` child-count wrapped to −26,943 in a shared trie node, so a whole rule class never matched in Go — and the decision digest depends on it | Reproduce with `wrapping_*`/`overflowing_*` at the oracle's width; pin it in a golden before using `checked_*`; "fixing" it is a divergence needing the defect-policy write-up |
| `Atoi` on huge values | `strconv.Atoi` on `99999...` returns an error Go code often ignores, clamping use to `MaxInt64`-style values | Port the parse-and-ignore verbatim; the golden pins the clamped result |
| Strings are bytes | `len` and slicing count bytes; `range` yields runes; invalid UTF-8 survives and decodes lossily **per byte** (1 vs 2 invalid bytes behave as 1 vs 2 runes) | Keep rules/paths as `&[u8]`/`Vec<u8>` semantics at the seam; where the port decodes, replicate Go's lossy replacement behavior; never assume utf-8-validity in names/values |
| Quote in errors | `strconv.Quote` writes `\x00`, `\u{a0}` forms where Rust `{:?}` writes `\0`, `\u{feff}` — error **text** is a compared contract | Port `strconv.Quote` exactly; build Go's error strings word-for-word, including exact status-line bytes like `HTTP/1.1 502 Bad Gateway\r\n\r\n` |
| nil vs empty | `nil` slice encodes `null`, empty encodes `[]`; nil map reads fine, writes panic | Encode both states distinctly in the port and pin both in goldens |
| regexp is RE2 | Acceptance differs from the `regex` crate on nested repetition (`(?:a*)*`-class), unknown POSIX classes, brace literals; error text is part of parse verdicts | Add a Go-verdict pass that pre-rejects/pre-allows exactly like `regexp/syntax` and rewrites the source so the compiled language matches; reject with Go's exact message text |
| Panics are behavior | A library panic (e.g. malformed-JSON prune) unwinds a caller's `recover` and leaves the body **unchanged** | Model panic as an outcome value (`DeleteOutcome::Panic` + input kept, siblings not over-panicked); never let a Rust panic stand in |
| Dead stores and dead paths | Go keeps fields/stores nothing reads (`transparentHosts`, some response-modifier routes never reach applied rules) and passes `nil` where a signature takes aliases | Replicate the structure, then prove it is a **structural no-op** with transcripts both ways; do not silently delete or silently revive — reviving dead code is a product change (the port revived Go's dead response-modifier pass only as an explicitly documented decision) |
| Verifier posture | TLS configs with `InsecureSkipVerify: true`, `RootCAs: nil` (OS pool), handshake deadlines | Replicate the posture and document it; hardening is a divergence with its own Errata line |
| DER bytes | `crypto/x509` ordering rules (extension order KU,EKU,BC,SKI,AKI,SAN; PrintableString-vs-UTF8 choice incl. `*`/bad chars; UTCTime cutoff 2050; two's-complement serials) are observable in leaf DER | Hand-roll a Go-parity writer; claim byte-exact only after hashing full leaf/TBS DER against goldens |
| Concurrency effects | singleflight dedupe, semaphore widths, retry-on-same-IP policy change observable counts even when the answer is identical | Port the *counted behavior* (1 query for 4 callers, retry transcripts) not just the result; reuse resolved answers where Go re-resolves, and document the seam so the dedupe still shows |
| Idle-connection timing | Go `http.Server` with `IdleTimeout: 0` waits forever between requests; `ReadHeaderTimeout` arms only after first bytes | Read the oracle's timeouts from code constants and reproduce the observable deadline shape (no deadline idle, armed on first byte), not a plausible default |
| Config written by Go | `encoding/json` emits `null` for nil slices; cache files keep Go's exact layout | Compatibility is READ-then-write: prove the reader on the oracle's own bytes (a real `inventory.json.gz`, real cache files), and write byte-identical text where the format is plain JSON; say plainly when a container (gzip) is not byte-compared |

## Porting the runtime, not the syntax

- Goroutines → tasks at the I/O boundary only; the decision path stays pure sync (enforce with a layering
  gate: pure crates import no async runtime).
- `defer` cleanup → RAII guards whose `Drop` is the single removal point — a leaked counter becomes
  unrepresentable, which is the goal where the oracle tracked counts and could leak them.
- Go's `io.Copy`-style raw relays stay raw byte relays; do not introduce a codec the oracle does not use
  on that path (the websocket fast path relays frames byte-for-byte with no parsing — no tokio-tungstenite there).
- Where the oracle calls into a C-free stdlib behavior (charset decode, gzip sniff 2-byte zlib heuristic,
  WHATWG label mapping), pick the Rust crate that is the *same algorithm's* twin (e.g. `brotli` =
  andybalholm/brotli; `encoding_rs` = x/net/html/charset lineage) and record the pairing next to the seam.

## Benchmarking against Go

- Mirror the oracle's benchmark names and semantics: reproduce its `Benchmark...` setup exactly (lists
  loaded+committed+frozen outside the timed closure, prepared requests reused, warm lazy caches), on a
  fixed deterministic sample of the real corpus (e.g. every 4th request).
- Gate at the oracle's ns/req number; median-of-5, applied only when the run spread stays under ~10%.
- Per-stage probes (which trie, which list scan, which gate) go in the plan doc — a total that passes
  hides a regression until the split shows it.
- When the oracle has a *performance* defect (a size check counting the wrong thing), mirror the
  observable class, note the measured cost honestly in the sign-off, and let the phase re-decide with
  numbers whether to keep an optimization.

## Library choices to argue with evidence

Recorded outcomes worth repeating as a decision posture (re-measure per project):
- A ready-made MITM/proxy crate was **rejected** when its handshake happened before any pre-handshake hook
  could fire — the plan needed raw-bytes interception; a hand-rolled accept loop won. Write the rejection
  and its reason into the plan doc, not just the commit.
- A dependency already in the lockfile via another crate may still need a licence label check before reuse
  (verify via `cargo metadata`, not vibes).
- When the decision path could be replaced by a third-party engine (e.g. `adblock-rust`), measure parity
  and gate-relevant extension coverage first — the golden digest, not popularity, is the spec.
