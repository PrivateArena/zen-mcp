# GT3-revisited (PS2 Gran Turismo 3 → native C++ reimplementation) — reference notes
Repo: github.com/matt-pulsipher/GT3-revisited. Language: C++20 (namespace gt3r), SDL3-only platform layer.
NOTE: task brief said "matching decompilation to C"; actual project is an independent reimplementation — "Neither emulator nor recomp: a native port with no PS2 code in it at runtime" (README FAQ). Legal model = clean-room from documented behaviour, verified differentially.

## Pipeline (input → intermediate → output)
- Input: user's disc image (.iso/.chd), read at runtime; program = `CORE.GT3` (compressed, load 0x00100000, entry 0x00100008) on ISO9660+UDF bridge disc, assets in `GT3.VOL` archive (docs/FORMATS.md).
- RE stage: `python3 -I tools/re/analyze.py game.iso /out/dir` → function bounds, RTTI class hierarchy + vtables, string/magic xrefs, Sony SDK labels, annotated disasm, Ghidra symbol file; output must stay outside repo (docs/dev/RE_TOOLKIT.md).
- Ghidra stage: `gt3tool core game.iso core.bin` (build flag -DGT3R_PROGRAM_TOOLS=ON) → import as Raw Binary, MIPS R5900 via ghidra-emotionengine-reloaded (docs/REVERSE_ENGINEERING.md).
- Spec stage: facts (layouts, constants, algorithms-in-prose, observed behaviour, original addresses) written to docs/specs/*.md + docs/behaviour/*.md + docs/formats/; code comments cite "physics §4.2" style (CONTRIBUTING.md rule 3).
- Implement stage: hand-written C++ in src/{sim,formats,disc,vfs,render,race,menu,game,...}; physics "ported routine by routine, same order of operations, PS2 single-precision float rounding reproduced in software" (README).
- Verify stage: tools/diffharness — small R5900 interpreter (ee.cpp, ee_fpu.cpp, ee_mmi.cpp, ee_vu0.cpp) runs ORIGINAL functions from user's disc and compares vs reimplementation over generated inputs → mismatch counts, max abs/rel error, differing inputs (docs/dev/DIFF_HARNESS.md).

## Toolchain
- tools/re/: analyze.py, locate_spec.py, version_map.py (cross-version address matcher), build_map.py (Concept-disc chain), program_map.py (regenerates program_map.inc address table across NTSC-U/PAL/NTSC-J/6 Concept discs), query.py, gt3re pkg; disasm backend rabbitizer > capstone (docs/dev/RE_TOOLKIT.md).
- tools/gt3tool: ls/extract/info/core + asset browser; commands registered via GT3TOOL_COMMAND macro (CONTRIBUTING.md).
- tools/diffharness: ~53 DIFF_TEST registrations; `--call ADDR f:1.57` single-fn exploration; `--probe functions.tsv` runs every leaf fn with dummy args to find missing opcodes (docs/dev/DIFF_HARNESS.md).
- tools/check_program_code.py: scans checkout for program-code leaks; program_locate.h stores only hashes of MASKED code (jump targets/GP offsets/address-halves cleared; loads-from-fixed-addr replaced by loaded value) so routines are found across builds without storing code or addresses (src/sim/exact/program_locate.h).
- Build: CMake 3.21+, C++20, SDL3 3.4+ (fetched), ccache presets (`cmake --preset dev`), targets gt3r_engine static lib + gt3r/gt3tool/gt3r_tests/gt3r_diffharness/gt3r-relay (CMakeLists.txt:2,77-331).

## Verification
- Differential parity, not byte match: identical results vs original per function up to whole physics ticks; "identical results on x86-64 and ARM" (README).
- Probe census: 4 344 leaf functions run; 3 736 return; remaining end on dummy-arg effects; only 6 unimplemented opcodes = vcallms (VU0 micro, out of scope) (docs/dev/DIFF_HARNESS.md).
- Unit tests need no game data (synthetic worlds: tests/*_synth.h); disc tests via GT3R_DISC env (every file of a format parses, every car builds, races run, saves round-trip); CI Linux/Win/macOS; fuzz targets -DGT3R_FUZZ=ON (CONTRIBUTING.md).
- Visual check: `gt3r <iso> --screen <id> --shot out.png`; region: PAL program has no 60 Hz path (constant PAL mode), exact tests check per-release behaviour (docs/specs/physics.md §12).

## Layout & conventions
- src/ modules: base(disc id, PS2 float helpers, original RNG), disc, vfs (mods layered over GT3.VOL — "everything through the VFS"), formats, input (virtual DualShock2 — engine logic reads PadState exactly as original), audio (SPU2-style mixer), video (own MPEG-2 decoder), render/scene (SDL_GPU: Vulkan/Metal, own GLES fallback), sim/exact (the ported race step), track, race, menu, game, net, platform, app (docs/ARCHITECTURE.md).
- "OVERLAYS.md" = Lua HUD overlays (mods), NOT code overlays; mods are permission-gated zips; same HUD mods work across GT3R/GT4R/TT (docs/OVERLAYS.md).
- Screens: GT3R_REGISTER_SCREEN; tests: TEST macro (tests/test_framework.h); asset loads only via Vfs/Volume (CONTRIBUTING.md style).
- Style: C++20, 4-space, ~120 col, snake_case fns, PascalCase types, trailing_underscore_ members; warning-free -Wall -Wextra /W4; comments explain why; header comments document file layouts.
- Docs split: FORMATS.md+docs/formats/ (file formats), docs/behaviour/ (what game does), docs/dev/ (how ours works), docs/specs/ (RE facts w/ NTSC-U addresses cited).

## Threads & timing
- Main thread: input + game logic + rendering; SDL audio thread pulls music via AudioEngine::feed, voice mixer from copy of voices (main thread never blocks on audio); movie decode on worker; bg pipeline creation (GpuContext::warm_pipelines); up to 5 threads build opponent car models; online recv on own thread (docs/ARCHITECTURE.md Threading).
- Simulation fixed at 60 Hz physics ticks; frames interpolated for higher refresh; game always runs 60 steps/s regardless of disc region.

## Gotchas & constraints
- Rule #1: NEVER commit the game program in any form — no disasm, no decompiler output, no listings, not even in issues/PRs; only masked-code hashes + addresses (CONTRIBUTING.md; tools/check_program_code.py).
- Rule #2: never commit game data/extracted assets/screenshots-as-fixtures; disc-dependent tests skip without GT3R_DISC; anything extracted while working stays out of repo (rule 4).
- RE outputs (analyze.py dir, label TSVs) live outside repo; labels passed on every run so names accumulate.
- Harness output containing original data (tables/dumps) must not be pasted into repo (DIFF_HARNESS.md).
- Tests write only to per-pid temp dirs (test::temp_path), never cwd; parallel via -j auto / --shard K/N (AGENTS.md, CONTRIBUTING.md).
- Address portability: tests name NTSC-U addresses; pa(addr) maps per-disc via program_map.inc; ~115 of 943 addresses lack Concept counterparts; DIFF_TEST_ALL only for exact tests on PAL/J.
- No AI stance: none stated (unverified: AGENTS.md is short, only build/test guidance).

## Extra method detail
- Asset research loop (docs/REVERSE_ENGINEERING.md): gt3tool ls/extract → compare same-kind files (all wheel/*) to separate header/counts/offsets → confirm with loader in Ghidra → decoder in src/formats/ + document in FORMATS.md.
- Fast entry points into Ghidra: RTTI strings Q29gt2k_menu…/Race…/Garage… (GCC 2.9x type-info → vtables → class hierarchy); Sony SDK identified by version strings and labelled out; VOL path strings (race/brake.bin, font/system.fmt) xref → format loaders.
- Multi-query pattern: open disc once, `gt3tool ls iso dir1 dir2` prints per-arg output; malformed menu file = nonzero exit (REVERSE_ENGINEERING.md).
- Program identification across discs: ProgramData locator (sim/exact/program_data.h) + CodeIndex masked-code hashes; harness prints `program version:`; tests use NTSC-U addresses via pa(addr)/Pa<> tables.
- Concept-disc address mapping chain: build_map.py — fn starts from function map, calls/accesses by aligned sequences, data from matched routines' refs (DIFF_HARNESS.md).
- src/sim/exact/ files: race.cpp/race_flow, ai_course, car_fields, course_ground, params_build, pad_read, program_tables.cpp (original table VALUES kept as data, checked per disc), hybrid.cpp, exact_snapshot (ls src/sim/exact).
- diffharness build: GT3R_BUILD_DIFFHARNESS on by default desktop, never linked into game; top-level CMake includes tools/<name>/devtool.cmake (DIFF_HARNESS.md).
- Region quirks in harness: course paths per region folder, paramdb_us/_eu, NTSC-J no virtual slot 4, per-region race-step regs/event ids (DIFF_HARNESS.md).
- Save interop: import/export PS2/PCSX2 memory cards + save editor (README Mods).
- Online: own relay server (tools/gt3r-relay, src/net), session codes, no port-forward; fuzz targets for protocol (docs/dev/ONLINE.md).
- RetroAchievements integration in Casual Mode (src/achievements, docs/dev/RETROACHIEVEMENTS.md).
- Releases: SHA256SUMS + gh attestation verify; unsigned, SmartScreen note (README Installing).

## Numbers
- Version 0.12.0 (CMakeLists.txt:2); 4 344 leaf fns probed / 3 736 return; 6 unimpl opcodes; ~53 diff tests; 9 spec docs + 8 behaviour docs; disc: 2048-byte sectors, boot ELF ~270 KB; Sony SDK: libgraph 2.2.2.1, libpad 2.2.0.0, libkernl 2.2.4.0; GCC 2.9x RTTI strings (docs/REVERSE_ENGINEERING.md).
