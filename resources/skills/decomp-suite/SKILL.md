---
name: decomp-suite
description: "Byte-matching decompilation campaign suite (vendored from Byrgenwerth-Labs/Game-Decompilation-Skill-For-Claude, CC BY 4.0): orchestrator for parallel matcher lanes in worktrees, matcher per-function loop, wall-identifier plateau triage, helper-recovery, permute, 37 code rules, byte-gate spec, native platform porting, port parity verification. Use when decompiling a game to byte-identical source or porting the finished source natively."
framework: matching-decomp
trigger: byte match
---

# Decomp Suite (vendored router)

The actual skills live in `.claude/skills/<name>/SKILL.md` with `references/*.md` beside them — read those, this file only routes. Upstream: https://github.com/Byrgenwerth-Labs/Game-Decompilation-Skill-For-Claude by lemiur, **CC BY 4.0** (attribution required; LICENSE and README.md kept here).

| Skill | Role |
|---|---|
| `.claude/skills/orchestrator/` | Campaign plan: pins project code-rules profile, cuts disjoint lanes, launches matcher workers in worktrees, 7-step merge hygiene |
| `.claude/skills/matcher/` | Per-function loop: evidence pass, ranked hypotheses, lifetime/recover-locals, finish-the-source checklist |
| `.claude/skills/wall-identifier/` | Plateau triage into 4 classes (masked/referent, inline/call-set, control-flow, register/schedule) in routing order |
| `.claude/skills/helper-recovery/` | Restore compiler-expanded accessors/macros from repetition + retail evidence |
| `.claude/skills/permute/` | Bounded frontier search for proven register/schedule residue only |
| `.claude/skills/decomp-code-rules/` | 37 numbered rules (R1-R37) with tier tags; fakematch-vs-genuine-idiom table; the two laws: the bytes win, and identical bytes alone are not a match |
| `.claude/skills/native-platform-porting/` | Post-match native port: HAL cut at the SDK API line, DiskStruct/RuntimeStruct split, tick-rate timing model, enhancements off by default |
| `.claude/skills/port-parity-verification/` | Verification ladder: per-function judge vs emulated machine code, deterministic lockstep, frame/audio metrics, playthrough |

The cross-skill contract: skills hold method only; each project supplies an `AGENTS.md` adapter mapping generic verbs (`build`, `match`, `diff`, `gate`, `rules`) to its own commands — see `.claude/skills/matcher/references/AGENTS-template.md`, whose byte-gate spec + "what the gate is blind to" table is the single most reusable artifact in the suite.
