---
name: rust-porter
description: "Rewrite an existing program in Rust with behavior parity, proven by goldens captured from the original before any Rust is written. Use when the user asks to rewrite, port, or migrate a project, service, or component to Rust, to plan or de-risk such a port, or to certify a Rust rewrite against the original. Before capture or port work on a Go source, read references/from-go.md; the same loop applies to other languages once their reference exists."
framework: rust
trigger: rust port
---

# Rust Porter

The original program is the **oracle**: its observable behavior, bugs included, is the spec.
A port is done when evidence says so — goldens replayed, digest matched, gates green — never "looks fine".
The loop mantra: **captured first, then ported, then replayed.**

Field-tested on a complete Go→Rust port (proxy engine + MITM + DNS + DPI, ~100 commits, 14 golden domains, byte-exact certificates, 26/26 daemon-vs-daemon parity).
The process below is that port's methodology, stripped of project trivia.

## Language references

| Source | Reference | Status |
|---|---|---|
| Go | [references/from-go.md](references/from-go.md) | available — read it before capture drivers or porting code |
| anything else | none yet | run this file's loop; when done, write `references/from-<lang>.md` from what the goldens taught you |

The process below is language-neutral; a language reference adds only mechanics (how to drive that
language's oracle, how to make captures deterministic there) and the traps that broke parity there.

## Phase 0 — De-risk the killer first

Identify the single technical risk that could force abandoning the port (usually a dependency that
has no true equivalent) and spike it before any engine work. Budget under a week.
Spike on real, frozen inputs; live probes are **evidence, not tests** — they run once and are quoted into the verdict.

**Done when:** a verdict doc records GO/NO-GO, the chosen library with measurements, each rejected
alternative with its rejection reason, and the fallback ladder. A rejection without a recorded reason
is sediment waiting to happen.

## Phase 1 — Plan before code

Write a dependency-ordered DAG of phases: pure decision cores first, I/O and composition last, the
riskiest OS-specific work near the end. Record the architecture decisions (ADRs) up front — engine-or-library,
where async may live, the data-compatibility promise, the cut list.
Every plan doc uses one fixed section order — `Goal / Read first / Design decisions / Steps / Deliverables / Acceptance gates / Risks fallback / Delegation notes` — and one phase runs per session, never mixed.

**Done when:** every phase ends in fenced **acceptance-gate commands** a stranger can run verbatim, and each phase names what it unlocks.

## Phase 2 — Pin the oracle

The oracle repo is read-only; the port never edits it.
Pin it by recording the full 40-hex commit into every capture's provenance.
Build one capture pipeline that all later phases consume; it starts honest (tiny but real) and grows per plan.

**Done when:** a capture run emits files stamped with the pinned commit, and the oracle's working tree is byte-clean after (`git status --porcelain` empty).

## Phase 3 — The per-unit loop

Run this loop for every unit — module, subsystem, or crate. Each step is a commit; the order is not negotiable.

1. **Inventory.** A table mapping every oracle site to its port module and golden domain: `source file:line | strictness/behavior | where consulted | status | owner`. The table is the completion checklist for the unit.
2. **Capture goldens FIRST.** Before writing the port, drive the oracle to record its behavior into checked-in transcripts. Determinism gate: **two consecutive capture runs are byte-identical**. Every golden is accounted: content hash, byte count, producing command, oracle commit. See "Determinism checklist" below.
3. **Port.** Write the unit against the inventory table. Keep the oracle's **seams** — port the decision into the one interface where the oracle isolates it, not around it.
4. **Replay.** A test replays each golden at the tier the unit demands (see "Evidence tiers"). A corpus-wide **decision digest** — one hash over every verdict on real inputs — is the engine contract: re-prove it unchanged in every later commit that touches the decision path, and bisect with checkpoints (every ~1024 inputs) so a divergence names its window.
5. **Hostile corpus.** Replay adversarial inputs (deep nesting, unterminated patterns, huge counts, non-UTF-8 bytes, bombs) for verdict equality, no-panic, and bounded growth. Never crash beats byte-parity: bound every parse path even where the oracle binds none.
6. **Bench gate.** Reproduce the oracle's own benchmark semantics (structures built once outside the timed closure, same corpora, same warm/cold choice) and gate the port at the oracle's number — median-of-5 runs, applied only when the spread is tight, recorded with the measured value.
7. **Sign-off.** Flip the phase row to done with measured results inline, add a change-log row naming the goldens (files/bytes), the gates and their exit codes, and the digest status; append an **Errata** line whenever a decision changed — plans may refine ADRs, never contradict them silently.

**Unit done when:** the fenced gate commands pass verbatim from a clean checkout, the workspace CI gate is green, and every inventory row is either done or named as deferred.

## Phase 4 — Whole-system parity

Decision-level parity is not enough for a running program:
run the oracle binary and the port **side by side** — same input bytes, same CA/config, same list corpora — and compare responses at the decision and byte level (scrub volatile fields like nonces first).
Then soak: drive mixed production-shaped traffic through the port and measure with external, honest instruments (fd count, RSS, connection table), asserting return-to-baseline and zero verdict mismatches.

**Done when:** a parity script reports every case MATCH or a documented divergence, it is **mutation-proved** (disabling one subsystem makes its DIFFs appear — a gate you have not broken is a gate you do not trust), and the soak verdict quotes its numbers.

## Phase 5 — Close with a PARITY-REPORT

One document, four sections: **replicated defects** (each with oracle site, port site, the pin that proves it, and whether it is observable), **intentional divergences** (each with its reason), **not ported** (each named with its reason — deferred is a decision, missing-by-accident is a defect), **unverified** (with the exact command to re-verify).

**Done when:** every difference the loop discovered sits in exactly one section, and the status document's tables match it.

## Defect policy

**Replicate the oracle; do not fix it.** A bug the corpus can reach must be reproduced exactly — fixing it silently changes verdicts and breaks the digest contract.
Diverge in only two cases, each written down at three sites (plan doc, parity report, commit message carrying the oracle `file:line`):
- the oracle crashes, hangs, or panics — port a bounded, documented outcome instead, and pin what the oracle's state would have been;
- the defect is a product bug a user would notice (a lost URL part, a mislabeled header) — keeping it is optional, documenting it is not.
When plan prose and captured bytes disagree, the captured bytes win; re-derive the prose from the evidence.

## Evidence tiers (name the tier you claim)

- **byte-exact** — generated artifacts compared as bytes (certificates, encodings, serialized caches). Strongest.
- **field-by-field** — structured transcripts replayed member by member (parsers, state machines, race scenarios).
- **verdict equality** — decision + attribution match where error text legitimately differs; label the comparison's scope.
- **digest** — one hash over the whole real-input corpus; the contract, with bisect checkpoints.
- **structural no-op** — when the oracle's plumbing has no observable effect, prove it with transcripts both ways instead of assuming or dropping it.
- **read-proven ≠ byte-proven** — a reader that parses the oracle's on-disk bytes is migration evidence; it does not claim your writer emits the same container bytes. Keep the two claims apart.

## Determinism checklist (applies to every capture)

- Fixed or injected clock — no wall time in a golden; production gets the monotonic clock, tests get the manual one.
- Ephemeral ports, machine paths, and per-run temp dirs scrubbed to sentinel tokens; no capture-machine absolute path survives (the drift gate rejects one).
- Random values masked: crypto bytes, generated identifiers, map-iteration order — replace with a sentinel (e.g. `@@R@@`), or constrain the input so the output is deterministic.
- Timestamps at date granularity so a same-day re-run is byte-identical.
- Input corpora pinned under content-hash with their own manifest, so a contract claim survives cache wipes.
- One writer per golden domain: a capture run may rewrite the accounting **only** for the domains it actually captured — otherwise a re-run silently re-attributes files it never touched (the laundering bug; scope it out with a gate).

## Gates ("guards say why")

Wire a single CI command running: format + lint-as-error + tests + the gates below.
Every gate prints what it prevents; an idle stub prints why it is idle — never silently vacuous.
- **drift** — sha256 of every golden vs its index; fails on drifted, vanished, or unaccounted files.
- **scoped-capture** — golden index vs `HEAD` with the captured-domain set; fails re-attribution.
- **layering** — dependency-graph walk enforcing which crates may reach async/UI code; allowlists are data with a `why` comment.
- **licences** — an allowlist; a copyleft transitive dependency fails the build.
- **unsafe / panic visibility** — deny `unwrap`/`expect`/`panic` at every crate root; an exception must be declared in that crate's manifest where a reviewer (and a stale-grant check) can see it.
- **cross-target** — every platform branch is registered; a new unregistered branch or a stale registration fails; compile-probe foreign targets and print "NOT COMPILED HERE" with the command rather than claiming silence.
A gate that was replaced (e.g. a `|| true` fallback that could hide a compile error) gets an Errata line naming the replacement.

## Commit and doc rhythm

Conventional commits, imperative, one behavior per commit, and the message **carries the evidence**:
oracle `file:line`, golden file + accounting numbers, gate names + exit codes, digest status, "twice-run byte-identical", "oracle porcelain 0".
Capture nodes are their own commit type, so "goldens BEFORE porting" is visible in history.
The overview document is living: its crate/module table flips status per landed phase; deferred work is listed there in named terms.
A fix ships together with a test that failed (or panicked) before it.
