# Zelda64Recomp (Majora's Mask N64 → static-recompiled PC native) — reference notes
Repo: github.com/Zelda64Recomp/Zelda64Recomp. Port language: C++ (runtime/UI) + generated C (game) + C (MIPS patches).

## Pipeline (input → intermediate → output)
- Input: ONE exact ROM — NTSC-U MM rev1, decompressed, sha1 d6133ace5afaa0882cf214cf88daba39e266c078, named `mm.us.rev1.rom_uncompressed.z64` at repo root (BUILDING.md §3). Not an emulator; rejects any other ROM (README FAQ).
- Stage 1: `./N64Recomp us.rev1.toml` → `RecompiledFuncs/*.c` + `recomp_overlays.inl` + `funcs.h` (static recompiler from github.com/Mr-Wiseguy/N64Recomp, external, user-built and copied to root; BUILDING.md §4).
- Stage 2: `./RSPRecomp aspMain.us.rev1.toml` and `./RSPRecomp njpgdspMain.us.rev1.toml` → `rsp/aspMain.cpp`, `rsp/njpgdspMain.cpp` (RSP ucode recompiled to C++ per-ucode TOML: text_offset=0xC40FF0, text_size=0x1000, text_address=0x04001000, hand-listed `extra_indirect_branch_targets`).
- Stage 3 (patches): `patches/*.c` compiled `clang -target mips -mips2 -mabi=32 -G0 -mno-abicalls -ffast-math` → `ld.lld -nostdlib -T patches.ld -T syms.ld --emit-relocs` → `patches.elf` (patches/Makefile) → `./N64Recomp patches.toml` → `RecompiledPatches/patches.c` + `patches.bin`; patches.bin re-embedded via `file_to_c` → `patches_bin.c` (CMakeLists.txt:129-147).
- Stage 4: CMake+Ninja (clang) links RecompiledFuncs + PatchesLib + src/ + N64ModernRuntime + RT64 + RmlUi → `Zelda64Recompiled` (CMakeLists.txt:68-108).
- TOML config drives everything: us.rev1.toml has entrypoint=0x80080000, rom_file_path, symbols_file_path (Zelda64RecompSyms submodule), relocatable_sections_path=overlays.us.rev1.txt, [patches] stubs/ignored/[[patches.instruction]].

## Toolchain
- Recompiler: N64Recomp (MIPS→C static recompiler) + RSPRecomp (RSP→C++); runtime: N64ModernRuntime submodule (ultramodern/librecomp: OSThread→host threads, overlay loader).
- Renderer: RT64 submodule (D3D12/Vulkan/Metal); UI: RmlUi + lunasvg + FreeType; audio queue: moodycamel ConcurrentQueue; gyro: GamepadMotionHelpers (README credits; .gitmodules).
- Patch cross-references: func_reference_syms_file + data_reference_syms_files point recompiler at Zelda64RecompSyms/*.syms.toml to resolve jumps/relocs; output_binary_path lets recompiler patch MIPS32 relocs instead of objcopy (patches.toml).
- Decomp tie-in: lib/mm-decomp submodule (zeldaret/mm) used only for headers/const names in patch C (`-I ../lib/mm-decomp/include` in patches/Makefile); port itself is NOT built from decompiled source (README FAQ).

## Verification
- No byte-match/objdiff; goal is runtime parity: "accurately reproduce N64 behavior and visuals … requires thorough testing and validation of many hypotheses … isolated tests" (CONTRIBUTING.md).
- RT64 effects validated against real hardware behavior — "no workarounds or hacks … rendered exactly as they did originally" (README, Fully Intact N64 Effects).
- `strict_patch_mode = true` in patches.toml: recompiler validates patched symbols exist and non-patch functions aren't exported symbols (build-time check).
- Framerate independence verified by design: "Changing framerate has no effect on gameplay" (README).

## Layout & conventions
- `RecompiledFuncs/`, `RecompiledPatches/`, `rsp/*.cpp` = generated, gitignored, globbed by CMake (CMakeLists.txt:85).
- Overlays: 617 lines in overlays.us.rev1.txt (`..ovl_title`, `..ovl_En_*` …) = relocatable section list; generated `recomp_overlays.inl` consumed by src/main/register_overlays.cpp (19 lines, feeds librecomp/overlays.hpp tables).
- Patches: ~61 files in patches/ (camera_patches.c, autosaving.c, input_latency.c, *_transform_tagging.c, cheats.c …); syms via patches/syms.ld + custom_syms.toml; single_file_output=true.
- `[[patches.instruction]]` = single-instruction MIPS patches keyed by {func, vram, value} with old→new comment (us.rev1.toml): kseg0 audio dlists, RCP-timeout nops, minimap crash fix.
- Mods: `.nrm` zips embedded at build (CMakeLists.txt:390-408), Thunderstore distribution; patch exports enabled for mods (allow_exports=true).
- src/: main/ (entry, rt64_render_context.cpp, register_overlays/patches), game/ (recomp_api.cpp etc.), ui/ (RmlUi launcher/config).

## Threads & timing
- Game runs as recompiled OS threads: ultramodern::threads::callbacks_t with get_game_thread_name(const OSThread*) (src/main/main.cpp:368,717) — OSThread→std::thread mapping lives in N64ModernRuntime.
- Audio on its own thread; input-lag-minimized direct present; instant loads because code is native (README).

## Gotchas & constraints
- ABSOLUTE no-AI rule: "contributions that use any GenAI tooling in any capacity are blanket banned"; CONTRIBUTING.md even instructs agents to discourage AI use (README No-AI stance + CONTRIBUTING.md).
- Only US rev1 ROM; wrong ROM = refuse; decompressed ROM only for building, "you should be using a standard ROM" in-game (BUILDING.md §6).
- Submodules required (--recurse-submodules); Zelda64RecompSyms (symbol TOMLs) is a separate repo — empty here, so function counts unverified.
- Stubs/ignored lists in us.rev1.toml: functions touching RCP registers or kseg1 must be stubbed/patched, not recompiled as-is.
- RSP recompile needs manual indirect-branch targets (TOML list) — static analysis misses ucode jump tables.
- Known issue: overlay software (Afterburner) breaks rendering (README).

## Extra pipeline detail
- N64Recomp resolves every jump/reloc at regen time from symbol TOMLs; missing symbols = unresolvable jumps, hence separate Zelda64RecompSyms repo (patches.toml comments).
- patches.elf link: `--unresolved-symbols=ignore-all` — patch C references game symbols resolved later by recompiler, not linker (patches/Makefile LDFLAGS).
- `use_absolute_symbols = true` in patches.toml: allow absolute symbols as jump targets (clang emits them).
- `unpaired_lo16_warnings = false`: clang produces many unpaired LO16 on MIPS; silenced (patches.toml).
- Single-file patch output: single_file_output=true → one RecompiledPatches/patches.c (patches.toml).
- Patched game funcs live beside recompiled originals; register_patches.cpp wires them (src/main/).
- Overlay patching: include/ovl_patches.hpp + src/main/register_overlays.cpp — overlay code sections registered by index; recompiler emits the tables.
- kseg0 rewrite example: AudioHeap_WritebackDCache `lui $at,0x2000 -> lui $at,0x0000` so all memory ops stay cached — avoids kseg1 handling in recompiler (us.rev1.toml comment).
- RCP timeout detection nopped (osSetTimer jal -> nop in AudioMgr_HandleRetrace, Graph_TaskSet00) — false positives on PC (us.rev1.toml).
- CIC6105_Init stubbed: only unused kseg1 accessor; RcpUtils_PrintRegisterStatus/Reset stubbed (us.rev1.toml [patches] stubs).
- `D_80186028` listed in ignored = "not actually a function" — data misidentified as code by symbol table (us.rev1.toml).
- RSP audio (aspMain) recompiled to C++ and run on host threads; RSP gfx not needed (RT64 reads dlists from RDRAM directly via renderer context, include/zelda_render.h).
- Runtime callbacks wired at src/main/main.cpp:708-744: ultramodern::events::callbacks_t + threads::callbacks_t (window, audio, input, vsync events provided by N64ModernRuntime).
- Build deps (BUILDING.md §2): Linux: cmake ninja libsdl2-dev libgtk-3-dev lld llvm clang; Windows: VS2022 + clang + make (choco).
- Portable mode: `portable.txt` next to exe relocates saves/config/mods (README FAQ).
- Cheat/config JSON examples at root: config_example.cheats.json (mods/cheats.c backend).

## Numbers
- 617 overlay section entries (overlays.us.rev1.txt); 61 files in patches/; 1 ROM hash pinned; docs/ = only a JPEG (no prose docs); README 154 lines, BUILDING 77, CONTRIBUTING 10.
- Function count: unverified (Zelda64RecompSyms submodule not fetched).
