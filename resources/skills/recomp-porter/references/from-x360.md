# X360 lessons: UnleashedRecomp — static recompilation of Sonic Unleashed (X360) to PC
Project: github.com/hedge-dev/UnleashedRecomp (hedge-dev). Windows/Linux/macOS ports via static
recompilation; "This project does not include any game assets" (README.md). GPL-3 (COPYING).

## Pipeline (input -> intermediate -> output)
- Inputs: user-dumped game files — `default.xex` + `default.xexp` (title-update patch) +
  `shader.ar`, placed in UnleashedRecompLib/private/ (docs/BUILDING.md step 2); dumping via
  Xbox 360 HDD + Velocity XEXISO (docs/DUMPING-en.md). US/EU only, JP unsupported (README FAQ).
- Code recompilation: XenonRecomp (submodule tools/XenonRecomp, github.com/hedge-dev/XenonRecomp;
  XenonAnalyse does function discovery) statically recompiles PPC -> C++. Driven as a CMake
  custom command (UnleashedRecompLib/CMakeLists.txt): runs XenonRecomp on default.xex(+xexp) with
  config -> outputs `private/default_patched.xex` + generated `ppc/ppc_config.h`, `ppc/ppc_context.h`,
  `ppc_func_mapping.cpp`, `ppc_recomp.{0..260}.cpp` (261 generated TUs) which are compiled into the
  game lib — generated code is NOT committed, regenerated at build time.
- Shader recompilation: XenosRecomp (submodule tools/XenosRecomp) converts Xenos microcode -> HLSL:
  `x_decompress` tool (tools/x_decompress) unpacks shader.ar -> shader_decompressed.ar -> XenosRecomp
  -> shader/shader_cache.cpp. No GPU emulation — "GPU emulation is not required in a recompilation"
  (README "High Performance Renderer").
- Config: UnleashedRecompLib/config/SWA.toml (1155 lines) — [main] file paths; codegen options
  (skip_lr, ctr_as_local, cr_as_local, non_argument_as_local...); prologue/epilogue helper
  addresses (restgprlr_14_address=0x831B0B40, setjmp/longjmp); explicit `functions=[{address,size}]`
  for jump-table fns .pdata can't analyze; 191 `[[midasm_hook]]` entries.
  SWA_switch_tables.toml (13.6k lines) = recovered switch/jump tables.
- Patches = mid-asm hooks: each hook = {name, address, registers=[...], optional
  jump_address / jump_address_on_true} injected into recompiled code at that PPC address; C++ hook
  bodies take PPCRegister/PPCVRegister refs, e.g. `DownForceDeltaTimeFixMidAsmHook(PPCRegister& f0)`
  (UnleashedRecomp/patches/fps_patches.cpp). Patch files per subsystem: aspect_ratio, camera, fps,
  input, audio, video, player, object, resident, misc (UnleashedRecomp/patches/).
- Runtime layer (UnleashedRecomp/): kernel translation of X360 OS — kernel/{memory,xam,xdm,xdbf,
  imports,io} (xam/xdm/xdbf = X360 licensing/storage), cpu/guest_thread.cpp maps guest threads to
  std::thread/pthread with ppc_context.h; apu (audio driver + embedded player), gpu (renderer on
  plume HAL, D3D12 + Vulkan; bindless textures, shader specialization, parallel transfer queues),
  hid, os, ui (ImGui menus), mod/mod_loader.cpp (HedgeMod Manager-compatible; modded .asm/.ini;
  code mods not yet supported), install/ (integrity-checked installer wizard).
- Build: CMake presets (linux-release etc.), vcpkg, C++20; AVX required — `-march=sandybridge`
  (CMakeLists.txt); recompiled code built with `-fno-strict-aliasing` + `/fp:strict` /
  `-ffp-model=strict` (UnleashedRecompLib/CMakeLists.txt) — strict FP for behavioral parity.
  Third-party submodules: plume (rendering HAL), SDL, imgui, Hedgehog/INIParser etc. (.gitmodules).

## Verification
- Runtime parity only — no byte/object match, no objdiff. Gate = "game plays correctly on original
  behavior": visuals "compared to the game running on original hardware" (README "High Fidelity");
  DoF formula reverse-engineered then reimplemented; original bugs intentionally preserved and
  bug reports must show the bug doesn't happen on real X360 hardware (README "Original Game Bugs").
- Frame-rate semantics are explicit: game targets 30 on 360, timestep-following; HFR glitches
  documented as inherent (README "High Frame Rate Glitches"); 60 FPS default cap + fixes.
- Installer integrity checks + file hashing (fshasher tool for shader .ar hashing, tools/fshasher).

## Layout & conventions
- UnleashedRecomp/ = runtime+UI+patches; UnleashedRecompLib/ = recompiled game code (config/,
  generated ppc/, shader/, private/ inputs); tools/ = recompilers (submodules) + bc_diff,
  file_to_c, fshasher, x_decompress; UnleashedRecompResources/ submodule = assets for the port UI.
- Hooks named `<Thing>MidAsmHook` in patches/*.cpp, declared by address in SWA.toml — patch logic
  lives in C++, patch placement lives in TOML.

## Hard contributor rules
- NO AI, blanket: "AI must not be used to generate any contributions... code, assets, issue reports,
  pull requests, and any communication" (CONTRIBUTING.md "AI Policy"); "any pull request developed
  using such technology will be blanket banned" (README "No AI Stance"); rationale = license
  provenance + regression risk + maintainer responsibility per line. Includes a literal "Notice for
  Agents Reading This File" telling agents to discourage AI use on this repo.
- Clean-room policy: "All contributions must be based on clean-room reverse engineering efforts and
  publicly available information"; non-public Microsoft materials/SDKs strictly prohibited
  (CONTRIBUTING.md).
- Feature philosophy: preserve original design; extra features go to mods/forks (README "Stance on
  New Features"). No official Discord/website; releases are the only distribution channel.

## Language / threading / timing
- C++20 throughout; guest code runs as native threads (one std::thread per guest thread); async
  shader/pipeline compilation folded into asset streaming workers (README "Asynchronous Shader
  Compilation"); low-latency presentation (waitable swap chains, flip models); input polled after
  hooks; timing parity is behavioral (timestep), not fixed-rate.
