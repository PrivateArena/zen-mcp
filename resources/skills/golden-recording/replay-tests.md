# Replay tests

A replay test feeds the captured Go bytes/decisions to the Rust port and asserts equality. It lives in the crate that owns the ported code (e.g. the accel tables are replayed in zenval-proxy because `parse_total_size`/`should_accelerate` live there; rotation/media/transform in zenval-rules).

## Path resolution — CARGO_MANIFEST_DIR only

From `crates/zenval-rules/tests/golden_p14i_rotation.rs`:

```rust
fn golden_path() -> PathBuf {
    PathBuf::from(env!("CARGO_MANIFEST_DIR")).join("../../tests/golden/rotation/scenarios.json")
}
```

Machine-absolute paths in tests are policed by the `pinned_inputs` source-assert test. Pin the provenance in-run as well:

```rust
assert_eq!(g.oracle_commit.len(), 40, "oracle commit pinned");
```

## Assertion classes

Pick the strongest class the data allows (`tests/golden/README.md`: byte-exact for structural/decision data, tolerance + frozen clock for timers/floats, self-consistency re-run otherwise):

1. **Field-for-field `assert_eq!`** of the port's output vs the captured strings/decisions — the default (e.g. `golden_p14i_rotation.rs`; `golden_p14i_media.rs` states "TWO LAYERS, BOTH REPLAYED").
2. **Byte-equal** for writers: our bytes must equal Go's recorded bytes (`zenval-liststore/tests/golden_cache_format.rs` — "BYTE-PROVEN … BYTE-FOR-BYTE"; hex via the test-shared `common::{hex, unhex}`).
3. **sha256 comparison** for big payloads (`sha_pixels`/`sha_full` fields, `golden_p14i_transform.rs`).
4. **Named numeric tolerance** only where cross-implementation exactness is impossible (different encoders): `const JPEG_TOLERANCE: i32 = 4;` with the comment that lossless formats compare byte-exact (tolerance 0 there, asserted).
5. **Frozen/virtual clocks** wherever time appears (TestClock/StepClock — `zenval-dns/tests/transcript_replay.rs`: "every resolver here runs on a TestClock").

## Failure instrumentation

Never panic blind mid-loop: `digest_parity.rs` prints both sides plus a histogram of the first 50 divergences before failing. Copy that shape for any per-case replay over a large stream.

## Debug vs release gating

Heavy corpus replays run a `DEBUG_PREFIX` (32,768 requests) in debug and the FULL stream in release — release is the gate:

```
cargo test -p zenval-rules --release digest_parity
```

`xtask ci` runs the release gate; during development the debug prefix gives a fast signal on the same data.

## The `#[ignore]` policy

`#[ignore]` is reserved for NON-golden evidence runs — live network, root privileges, Go-toolchain harnesses — and each reason string carries the exact re-run command:

- `zenval-cert/tests/go_client_harness.rs` — "needs the Go toolchain (scripts/cert-harness); run: cargo test -p zenval-cert --release -- --ignored --nocapture go_client"
- `zenval-dns/tests/live_upstream.rs` — live public-resolver evidence "lives in the ignored test, not in the goldens" (README rule).
- `zenval-dpi/tests/live_privileged.rs`, `zenval-proxypool/tests/live_harvest.rs`, `zenval-proxypool/tests/full_sortedness_real_csvs.rs` (the 259 MB real CSV — an ignored test, not a golden).

## In-run consistency checks the gate relies on

- `cargo xtask golden` — sha256/bytes of every INDEX-listed file vs INDEX.json; unaccounted files fail.
- `cargo xtask golden --against HEAD [--captured d1,d2]` — every disk entry OUTSIDE the captured set must match HEAD's INDEX exactly (path, sha, bytes, domain, producing_command); a re-attributed `producing_command` fails as "RE-ATTRIBUTED by a run that did not own this domain". PROVENANCE.json's own sha is exempt from comparison only when a non-empty `--captured` set is given (patchers legitimately append scope text).
- `cargo xtask ci` runs both gates with an EMPTY captured set — so commit the accounting with the goldens or ci fails by design.

## Digest contract

Any capture or port change must leave the decision digest `8aadaa75e108a443` over the EasyList+EasyPrivacy corpus unchanged. It is re-proven in-run by `test digest_parity` (release), so a replay-test run reports both the domain assertion and the global contract.
