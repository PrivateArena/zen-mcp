---
name: console-recomp-ps2
description: "PS2-to-PC static recompilation suite for ran-j/PS2Recomp projects: read an ISO, write a TOML, drive recompile phases, decode GS/VIF/GIF packets, TIM2, VAG sound, memory-card saves, DualShock2 pads, pnach patches; with STATE.md project memory, triage-to-owner routing, and tested format scripts. Use when the user recompiles, ports, or debugs a PS2 game running under PS2Recomp."
framework: ps2
trigger: ps2 recomp
---

# Console Recomp PS2 (vendored)

Vendored from https://github.com/Jakeschincariol/console-skill (MIT, (c) Jake Schincariol), which derives from https://github.com/hkmodd/ps2-recomp-Agent-SKILL (MIT). Hardware facts in the reference docs are their authors' work, checked against PS2Recomp and community tools; keep their provenance headers when editing.

This folder is a suite of 11 sub-skills; each subfolder has its own `SKILL.md` plus `reference/` docs and stdlib-only Python tools. Read only the sub-skill the current problem names:

| Sub-skill | Reach for it when |
|---|---|
| `console-reverse/` | Start here: ISO → PS2Recomp TOML, 6-phase port machine, STATE.md init |
| `console-backend/` | Recompiled code crashes/hangs; log-to-fix taxonomy |
| `console-tester/` | Run, judge PASS/HANG/CRASH/FAIL, triage crash lines to owning sub-skill (`triage.py`), A/B vs emulator (`abdiff.py`) |
| `console-graphics/` | GS/VIF/GIF packet decode (`gspacket.py`), TIM2 textures |
| `console-sound/` | VAG/SPU2 ADPCM encode-decode (`vag.py`) |
| `console-saves/` | Memory card format, `.psu` |
| `console-controller/` | DualShock2 report bytes |
| `console-levels/` | Level/asset extraction, TOC + entropy detection (`datascan.py`) |
| `console-physics/` | Float constants hunted from ELF (`tune.py`) |
| `console-mod/` | pnach patches, hook placement |
| `console-anywhere/` | Toolchain doctor, packaging guard (refuses game files) |

Guardrails that survive vendoring: bring-your-own-disc; nothing game-derived is committed; `console/STATE.md` is the single source of project memory across sessions.
