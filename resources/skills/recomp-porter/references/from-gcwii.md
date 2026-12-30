# GC/Wii lessons: dusklight — reverse-engineered reimplementation of Twilight Princess
Project: github.com/TwilitRealm/dusklight (TwilitRealm). CC0 license (LICENSE.md). Plays with the user's
own original disc; "does *not* provide any copyrighted assets" (README.md).

## What it is (third archetype: native reimplementation, not a recomp)
- Not static recompilation of machine code and not a byte-matching decomp in-repo: it is a
  hand-written C++ reimplementation of TP whose source derives from the zeldaret/tp matching
  decompilation ("Dusklight is based on the Twilight Princess decompilation", README.md), compiled
  NATIVELY (x86/ARM) and run against original disc assets through a re-implemented console runtime.
- Runtime engine = Aurora (extern/aurora, encounter/aurora): GC/Wii OS reimplementation on PC —
  DVD API, memory CARD, THP video, RmlUi, D3D12/Vulkan/Metal backends (CMakeLists.txt
  AURORA_ENABLE_DVD/CARD/THP/RMLUI); "Powered by Aurora" badge (README.md). UI framework = Borealis
  (extern/borealis, also source of version detection).
- Verification = runtime parity only: the game must play through with original assets; no objdiff /
  byte gates in this repo. Matching work stays upstream in zeldaret/tp (GC-only match), so even Wii
  discs get the GC HUD (README note). Supports all commercial discs except Wii Korean
  (README "Dump your game"); disc formats ISO(GCM)/RVZ/WIA/WBFS/CISO/GCZ via `--dvd` (docs/building.md).

## Pipeline (input -> intermediate -> output)
- Input: user's dumped .iso/.rvz; game code = src/** C++ (decomp-derived) + libs/** (JSystem,
  PowerPC_EABI_Support, dolphin, revolution, freeverb, TRK_MINNOW_DOLPHIN — SDK shims reimplemented).
- Intermediate: plain CMake build (CMake 3.25+, C11/CXX23; presets per platform:
  windows-msvc/clang-cl, linux gcc/clang, macos clang, + ASAN variants; docs/building.md).
  Source list = files.cmake (1685 lines), grouped by original module: DOLZEL_FILES, Z2AUDIOLIB_FILES,
  SSYSTEM_FILES, JSYSTEM_LIBRARIES, REL_FILES (actor d_a_*.cpp modules), DOLPHIN_FILES, DUSK_FILES.
- Output: native exe/app; asset loading straight off the disc image (src/dusk/dvd_asset.cpp),
  save states, achievements, randomizer support.

## Layout & conventions
- src/ mirrors zeldaret/tp module dirs: c/, d/ (actors), f_ap/f_op/f_pc (actor/scene exec),
  m_Do/m_Re (do/re boot layers), lingcod, SSystem, Z2AudioCS/Z2AudioLib, REL, NdevExi2A,
  TRK_MINNOW_DOLPHIN. src/dusk/ (95 entries) = PC-specific layer: OS shims (OSThread/OSMutex/
  OSReport/OSContext), audio backend (DuskDsp, Adpcm, DuskAudioSystem), UI (src/dusk/ui: ImGui +
  RmlUi widgets, achievements, command console), mods loader (src/dusk/mods: catalog, manifests,
  code_patch via funchook), autosave, game_clock, discord_presence.
- platforms/ = per-OS glue (windows, freedesktop, macos, ios, tvos, android); mods/ = sample mods
  (luau_runtime — Lua-based scripting, randomizer, ao_mod, audio_mod, template_mod); docs/ =
  building, code-conventions, jaudio (JAudio v2 format research: JAISoundID bitpacking, /Audiores
  layout), modding (moved to docs.twilitrealm.dev), ios-install-altstore.
- Tooling: tools/mant_tear_exporter.py (texture-tear PNG export from d_a_mant.rel),
  tools/saves_to_states_json.py (TPGZ saves -> states.json for the randomizer/achievements).

## Hard contributor rules (docs/code-conventions.md, README.md)
- AI: "we do not accept contributions that are primarily AI-generated and will close your PR if we
  suspect as much" (README.md); website warns about "AI-generated misinformation" clones.
- Upstream-first: fixes/cleanup that apply to the original decomp should be PR'd to zeldaret/tp.
- Delineate Dusk changes: keep original code in place under `#if TARGET_PC`; UB fixes under
  `#if AVOID_UB` (229 files reference TARGET_PC).
- Memory: original code's global operator new overloads (strict heap tree) replaced with
  JKR_NEW/JKR_DELETE macros (include/JSystem JKRHeap.h) to avoid PC linkage headaches.

## Language / threading / timing
- C++23 / C11; guest OS concepts reimplemented as native primitives (OSThread over std::thread,
  m_Do_dvd_thread etc. kept in decomp shape); game_clock module for frame pacing; audio via
  decomp'd JAudio + DSP emulation shim (DuskDsp/Adpcm); GPU via Aurora (no display-list emulation
  of the original driver semantics beyond what accuracy needs). Best-effort D3D11/GLES for old HW,
  full accuracy needs D3D12/Vulkan 1.1+/Metal (README).

## Transferable pattern
- "Decomp-derived source + console-runtime reimplementation library (Aurora) + original-asset
  loading" = the reimplementation track: cheapest contributor onboarding (normal C++ build, no
  pinned toolchain), but accuracy lives in the runtime shim layer and #if TARGET_PC divergence —
  verification is playthrough parity, upstreamed matching stays in the decomp repo.
