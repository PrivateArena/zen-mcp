# PS1 lessons: SymphonyRecomp (static-recomp track) + NFSHS-PSX-decomp (matching-decomp track)
# (An earlier draft here mixed in CrashBandicootXS-decomp — that project is GBA, different toolchain, not PS1/splat.)

## A. SymphonyRecomp — static-recomp track (PS1 SotN -> PC)
- Style: STATIC RECOMPILATION. README.md: "This project is a 'RE'comp. It is NOT a 'DE'comp";
  "made using RecompOne to statically recompile the game, it also used some references from the decomp
  to help name functions and make patches" (README.md, "How Was This Made?").
- Engine: RecompOne (github.com/BlackLabelHQ/RecompOne, git submodule, C#/.NET 10). Port itself is a
  csproj referencing RecompOne.Runtime / .UI / .UI.BigPicture (RecompOne.SoTN.csproj).
- Pipeline: disc bin/cue or CHD (hard-named USA NTSC files in disc/) -> RecompOne reads config/sotn.json
  -> emits C# game code to ../generated (config/sotn.json "game.output") -> compiled into the port exe;
  dev builds do not auto-update (README.md build section).
- Input addressing: PSMemory with 8 MB RAM, `Entry.Run(new PSMemory(0x00800000), ...)` (Program.cs);
  game code runs against an emulated-address memory model (IMemory/CpuContext in patch hooks).
- Overlays: config/overlays.json lists ~dozens of PS1 overlays (DRA.BIN, BIN/RIC.BIN, ST/<stage>/<x>.BIN)
  each with file, per-overlay funcMap (config/funcmaps/*.json) and load base (0x800A0000, 0x8013C000,
  0x80180000...). Overlays are extracted from the disc image at recompile time.
- Funcmaps: JSON arrays {address, name, size} (config/funcmaps/main.json: "0x8001112C","LoadTPage",236).
  Names borrowed from the SOTN decomp project. This is the symbol layer — no asm dirs, no ld script.
- Patches = function hooks: config/patches/*.json declare {overlay, function, mode: pre|post,
  target: Recompiled.SomeClass.Method}; C# hook bodies live in patches/ (e.g. patches/widescreen/*.cs,
  patches/qol/QualityOfLife.cs). Hook signature: `static bool PreX(CpuContext c, IMemory m)` returning
  true = fall through to original code (patches/widescreen/ActorFadePatch.cs).
- Variants: config/variants/dialogue.json — conditional rewrite rules at recompile time
  (replaceCall, guardCall, replaceImmediate by op/value/occurrence, onEnter/onExit role hooks) used for
  the translation/dialogue system. This is a "same function, different body per build/mode" mechanism.
- Runtime parity, not byte match: verification = the game plays correctly; no objdiff/byte check.
  Extras built on top of hooks: events (events/*.cs raise GameEvents inside recompiled renderer),
  wrappers/ (C# modding API: GameApi, Player, Stage...), mods submodule, Thunderstore mod hub
  (Program.cs ModHub.ExternalUrl), auto-updater, cheats/rando/tracker menus.
- Rendering/audio: OpenGL >=2.1 + OpenAL (README prerequisites); FrameInterpolation toggle
  (Program.cs RecompOne.Runtime.Features.FrameInterpolation).
- Contributor rules: NO AI — "PRs made with AI will be rejected innately... permanently banned"
  (README.md "Warning To AI Bros"); don't discuss recomp on the decomp Discord; no OSS license, forks
  must disclaim affiliation.
- Reusable pattern for an agent skill: JSON config (game id/cue/funcmap/include) + overlay table +
  pre/post hook patches + rewrite variants + memory-model runtime + C#-generated code = the modern
  recomp stack shape (same as zzant/RecompEngine family).

## B. NFSHS-PSX-decomp — matching-decomp track (PSX NFS High Stakes, `nfs4-f.exe`, EA 1999)
- Style: BYTE-MATCHING decompilation, "in the Silent Hill decomp mould: splat-split asm,
  INCLUDE_ASM-based mixed translation units, and objdiff per-function matching" (README.md).
  Sibling "compile+link+run" reconstruction tree lives separately; matches are backported to it
  (METHODOLOGY.md "Backport rule").
- Toolchain (README.md "Toolchain"): original built with SN/PsyQ 4.3 = cc1 GNU C 2.8.0 (CC1PSX.EXE)
  + cc1plus (CC1PLPSX) + ASPSX 2.77. Driven as: cpp -> real cc1/cc1plus -> maspsx (vendored
  tools/maspsx/, `--aspsx-version=2.77 -G4`, forces `as -G0`) -> GNU as (mipsel-none-elf binutils 2.43)
  -> ELF -> ld -> objcopy. Flags `cc1 -O2 -G4`. splat run under Python 3.12 (rabbitizer/spimdisasm).
- splat config: configs/nfs4.yaml — PS-EXE @0x80010000, sha1 b48ea345..., gp_value 0x8013C54C,
  section_order .rodata/.text/.data/.sdata/.sbss/.bss, header+code+data segments (front overlay
  integrated into the image), custom include/decomp/include_asm.h, macro.inc glabel/jlabel/dlabel
  (jlabel global for cross-object jump tables). configs/symbol_addrs.txt generated from the retail
  link map rom/NFS4.MAP by tools/gen_symbols.py (cfront names folded, case clashes fixed).
- Layout: src/*.c = INCLUDE_ASM stubs + matched C; asm/nonmatchings/**.s per function; asm/data +
  asm/header.s; linkers/nfs4.ld (splat) + linkers/nfs4_recon.ld (generated, committed, "do not edit
  by hand"); recon/ = the reconstructed C/C++ lane that the production build actually compiles
  (BUILDING.md: "src/ and asm/nonmatchings/ belong to the older split lane"); include/decomp/types.h
  q19_12 fixed-width aliases; objdiff.json units target expected/*.o (asm) vs build/*.o (C).
- Verifiers (no asm-processor in this repo — objdiff + scripts instead):
  (1) per-function objdiff fuzzy_match_percent, `tools/build.py --skip-asm` +
      `objdiff-cli report generate` (README "Progress tracking"), ingested by decomp.dev via
      .github/workflows/report.yml (Windows runner; TOOLCHAIN_ZIP_URL secret since cc1 is copyrighted);
  (2) per-function gate `python tools/verify_asm.py <recon-file> <Symbol>` — "sole authority",
      polarity `-`=ours `+`=oracle, nm-phantom check for unlinkable call targets (AGENT_GUIDE.md §2);
  (3) whole-image: tools/full_link.py "covered words 309036 identical 309036 (100.000%)";
  (4) honest_measure.py (OVERLAP AUDIT + FOREIGN LABELS guards) and relink.py gate "GATE: GREEN"
      (BUILDING.md "Checks to run after a change"); (5) MATCH_PROGRESS.txt: TOTAL 3494/3494 at 100%.
- Linker-script verification: tools/gen_ld.py regenerates placement from retail addresses +
  link_stripped_check.py vs extracted PsyQ 4.3 lib blobs; linkers/*.json/.ldfrag carry extra data/
  bss/rodata placement and retail dead-stripped functions (linkers/link_stripped.json).
- Three build routes (BUILDING.md): A = GNU-as + pinned .ld, byte-identical NFS4.EXE (sha1 c5c60d45..)
  + FRONT.BIN (d6c5b5d1..) via `tools/build_iso.py --no-iso` -> full_link.py -> elf_to_exe.py --split;
  B = real ASPSX 2.77 + PSYLINK 2.73 + CPE2X (layout measurement only, NOT byte-identical — ASPSX
  can't reorder delay slots, Sony libs were gcc 2.7.2 + 16-byte section rounding);
  C = the ORIGINAL link: ccpsx+ASPSX + SN's SLINK `/strip` + Sony prebuilt LIB*.LIB (LIBCD from 4.4!)
  + CPE2X — byte-identical since 2026-09-22, all sections exact (BUILDING.md Route C table).
- Overlay truth: FRONT.BIN is a raw overlay loaded over the zero-filled `bigBuf` reservation in
  .rdata; rom/nfs4-f.exe = NFS4.EXE with FRONT.BIN merged into that hole (BUILDING.md "What the two files are").
- mips_to_c + permuter workflow (METHODOLOGY.md): m2c (`m2c-updated`, `--target mipsel-gcc-c
  --reg-vars a0,...,t0,...`) reads the exact target register allocation; decomp-permuter via
  tools/patch_permuter.py + permute.py + run_permuter.py `-j N --stop-on-zero`; seed from the
  SMALLEST-residual base, strip register pins before permuting; winning mutation class = hoist
  `*ptr` into its own pseudo. Oracle = `disasm-v4.txt` (~348k lines) disassembly dump.
- Hard rules (METHODOLOGY.md "The hard rules"): 100%-only (no 99%); asm oracle is authority;
  DATA-MAT mandatory — materialize every absolute-VA global in its owning .cpp the same commit as
  the match; backport whole byte-verified bodies (+data) to the run-tree, stripping only
  `register…asm("$N")` pins; provenance rule — bodies from the reconstruction tree, never m2c raw
  output; permuter tricks must carry `/* matching aid (permuter) */` comments.
- Agent/contributor rules (AGENTS.md, AGENT_GUIDE.md): NO LICENSE GRANTED, all rights reserved
  (LICENSE); pin-free project — `register x asm("$N")` BANNED, zero-insn `__asm__` fences allowed as
  instruments, non-empty asm templates = "hand-asm smuggling" (AGENT_GUIDE §4.4 policy table);
  never edit tools/*.py (orchestrator-owned); compiler-identity map settled per cluster (game C++
  2.8.0, syslib mostly 2.7.2 cc1_272 lane, libmath = Sony prebuilt, no source ever existed);
  SLD (SYM debug line tags) = retail statement order; SYM 8c block = local/allocation budget.
- Scale of tooling: 146 python tools (tools/, ~25k lines); CI green on Windows; decomp.dev live.
