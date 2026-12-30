---
name: recomp-porter
description: "Rebuild a console game binary as native PC code at proof-grade fidelity: matching decompilation (byte-identical rebuild), static recompilation (guest machine code to C/C++ with a runtime shim), or clean-room reimplementation. Use when the user asks to decompile, recompile, reverse-engineer, or port a console game (PS1, PS2, N64, GameCube, Wii, Wii U, Switch, Switch 2, Xbox 360) to PC, or to certify such a port against the original. Before toolchain or lane work on a specific console, read the matching references/from-<console>.md."
framework: multi-console
trigger: game recomp
---

# Recomp Porter

The original binary is the **oracle**: its observable behavior, bugs included, is the spec.
A port is done when evidence says so — the byte gate hashes, or A/B traces agree, or the parity ladder is green — never "looks fine".
The loop mantra: **pinned first, then lifted, then replayed.**

Distilled from field reports of shipping projects (Zelda64Recomp, mkw-recomp, botw decomp, NFSHS-PSX-decomp, UnleashedRecomp, GT3-revisited, dusklight, SymphonyRecomp) and from three strong agent-skill suites (decomp-suite, console-recomp-ps2, re-skill in this vault).

## Step 0 — Pick the archetype

Three architectures exist; they differ in what "done" means. Choose one, or chain them (decomp feeds a recomp's symbols; decomp becomes the base of a reimplementation).

| Archetype | What ships | Proof of done | Real cost |
|---|---|---|---|
| **Matching decomp** | C/C++ that recompiles with the original toolchain to a bit-identical retail binary | whole-binary hash gate | slowest; needs the exact original compiler; highest RE knowledge |
| **Static recomp** | machine code transpiled to C/C++ + runtime shim; original binary never shipped at runtime, or lifted from a pinned dump | runtime parity: A/B vs emulator/console, frame capture diffs | fast to first boot; shim never ends (every game finds a new import) |
| **Reimplementation** | clean-room engine reading original disc assets | differential vs original code (interpreter harness) + playthrough parity | legally the most separable; loses exactness outside what was probed |

**Done when:** the archetype and its proof-of-done are written down in the project's state file, and the phase below matches them.

## Step 1 — Read the console reference

| Console | References file | Flagship exemplars |
|---|---|---|
| N64 | [references/from-n64.md](references/from-n64.md) | Zelda64Recomp (recomp), zeldaret/mm (decomp) |
| PS1 | [references/from-ps1.md](references/from-ps1.md) | NFSHS-PSX-decomp (decomp, splat+PsyQ 4.3), SymphonyRecomp/RecompOne (recomp) |
| PS2 | [references/from-ps2.md](references/from-ps2.md) | GT3-revisited (reimpl), jak-project; for PS2Recomp-run ports also read the `console-recomp-ps2` skill |
| GameCube / Wii | [references/from-gcwii.md](references/from-gcwii.md) | dusklight (reimpl over zeldaret/tp), Wiicompiled |
| Switch | [references/from-switch.md](references/from-switch.md) | zeldaret/botw (decomp, viking+objdiff), totk-pc-recomp |
| Switch 2 | [references/from-switch2.md](references/from-switch2.md) | mkw-recomp, dkb-pc-recomp |
| Xbox 360 | [references/from-x360.md](references/from-x360.md) | UnleashedRecomp (XenonRecomp PPC→C++) |

Run this file's loop for any other console; when the port teaches you its mechanics, write `references/from-<console>.md` in the same shape (Pipeline / Toolchain / Verification / Layout / Gotchas / Numbers).

## Universal laws

1. **Pin the oracle.** One exact user-owned binary, full hash + version in every capture's provenance. Bring-your-own-disc: keys, decrypted dumps, and game content never enter the repo; a packaging guard that rejects game bytes beats a README warning.
2. **A check that tested nothing is a failure.** Read the count, not the colour: zero functions compared, zero files scanned, or a skipped input is not a pass.
3. **The gate is the whole artifact.** For matching decomp, a function is done when the whole linked binary still hashes to retail (plus the blindness guards: clean rebuild, fresh compiler, coverage counted — see decomp-suite's byte-gate spec). For recomp/reimpl, parity runs carry timeouts and verdicts from log markers, not exit codes.
4. **First divergence = root cause.** Emulator or original hardware is ground truth; diff traces until the first register/frame/state divergence, fix that, re-run. Later divergences are symptoms.
5. **State survives the session.** One `STATE.md` (rules header, phase enum, crash table with fix-type, causal "learned patterns"), per-lane findings files, a dead-ends log (tried / failed because / better approach). An interrupted session loses everything it only had in its context.
6. **Three strikes, then read.** Same failure 3 times → stop, load the console reference and the tool's docs before attempt 4. 10 fruitless tool calls → log a dead end, split the task.
7. **Mind the context bombs.** Never enumerate generated-code dirs (30k files); count them. Never clean-build a 30-hour project; know your build's cost.
8. **No stealth emulation.** A native port cuts its HAL at the SDK API line and reimplements that SDK; a guest-RAM array or opcode switch inside a "native" build is an emulator in a trenchcoat. Timing is explicit ticks/snapshots/interpolation, never frame counts.
9. **Preserve the bug.** Original behavior, glitches included, is the spec; enhancements ship off-by-default. Deviate only with a recorded exception comment.
10. **Respect the target project's policy.** Many decomp/recomp projects ban AI contributions (Zelda64Recomp, UnleashedRecomp, dusklight, SymphonyRecomp). Read CONTRIBUTING/AGENTS first; private agent work is fine, upstream PRs from agents are not, and human review owns merges.

## Phase loop

One phase per session; each phase ends in fenced acceptance-gate commands a stranger can run verbatim.

**P0 De-risk the killer.** Spike the single risk that could abandon the project (no working original compiler for matching; an unliftable instruction set; a GPU backend). Budget under a week, on frozen real inputs.
*Done when:* a verdict doc records GO/NO-GO, the archetype, chosen toolchain with measurements, rejected alternatives with reasons.

**P1 Pin and inventory.** Hash the binary, identify region/version, decompress or unpack before any disassembly, and classify every byte of the input: code / data / asset / padding (Data-Range Map starts "full file unclassified"). Build the symbol/funcmap inventory.
*Done when:* two repeated inventory runs are byte-identical; every byte of the input has a class; the pinned hash is in the state file.

**P2 Lift or match, per unit.** Run the per-unit loop in lanes of disjoint files: inventory table → capture evidence (disassembly, relocations, strings, git history of the upstream decomp) → write → gate. Cheap wins first: near-duplicate functions, library fingerprinting, cross-build name carryover. Route plateaus with the 4-class wall triage; keep register/schedule experiments bounded (islands + frontier), and treat fakematches as debt to fix, not wins.
*Done when:* every unit in the lane table is gated or listed with its blocker; score reported as two numbers (units done, bytes/behavior matched).

**P3 A/B to first divergence.** Boot under the runtime; drive scripted input replays; diff against emulator/console trace or console screenshots to the first divergence; fix; repeat. Judge runs from log markers with hard timeouts and process-tree kills.
*Done when:* the regression list of milestone commands (boot → menu → level → credits) is green.

**P4 Parity ladder.** Function-level judge vs emulated machine code → subsystem compare → deterministic lockstep (tick-aligned state digests, seeded RNG, note async loads and thread order as variation) → frame/audio metrics with thresholds measured reference-vs-reference → full playthrough. No level replaces another.
*Done when:* a report table matches each claim to the level that proves it, with planted-fault validation that the harness fails when fed a wrong answer.

**P5 Native layer.** HAL reimplemented at the SDK line; guest thread → host thread mapping; fixed-rate sim with interpolation (framerate changes gameplay by zero); DiskStruct/RuntimeStruct split for save/asset containers; enhancements behind off-by-default flags; optimize only after parity.
*Done when:* timing model verified by the framerate-independence test; every stub is fatal-or-noted, never silent.

**P6 Release hygiene.** Packaging guard rejects game bytes by magic number; provenance headers on every vendored fact; upstream attributions intact; dead-ends log pruned; state file closed out.
*Done when:* a fresh clone + user-supplied disc reproduces the gates, and the repo scans clean of game content.

## Tools you will meet

Matching decomp: `splat` (split YAML), `mips_to_c`/`m2c`, `objdiff`/asm-differ, `decomp-permuter`, `asm-processor`, original-period compilers (PsyQ, agbcc, CW, VC6, clang pins).
Static recomp: per-ISA lifters (N64Recomp, RecompOne, XenonRecomp, AArch64 lifters), funcmap TOML/JSON/CSV, debuggable emulators via MCP (Ghidra, PCSX2) for A/B.
Never inline throwaway RE scripts — write `tools/<name>.py`, stdlib-only, and keep them; the decomp-suite suites ship tested decoders worth copying (gspacket, vag, memcard).

## Sources

Method distilled (not copied) from: Game-Decompilation-Skill-For-Claude / decomp-suite (CC BY 4.0, lemiur), console-skill (MIT, J. Schincariol), ps2-recomp-Agent-SKILL (MIT, hkmodd), re-skill (MIT, vgrichina), and the exemplar repos named per console. The two vault suites above hold the full per-skill detail; this file is the cross-console spine.
