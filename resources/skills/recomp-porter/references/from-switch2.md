# mkw-recomp (Mario Kart World, Switch 2 → static-recompiled PC native) — reference notes
NOTE: despite the task brief saying "Wii Mario Kart Wii", the actual repo at github.com/adriadam10/mkw-recomp recompiles
Mario Kart World (Switch 2, v1.0.0/1.8.0/1.9.0) to x86-64/AArch64. Port language: C runtime, Python tools, generated C game code.

## Pipeline (input → intermediate → output)
- Input: user's decrypted dump — `exefs/`+`romfs/` folders or `.nup`/`.nx`; NSOs `main`, `subsdk0`, `sdk` (+`subsdk1` on 1.8.0+) (ARCHITECTURE.md §1). No keys/decryption ever (AGENTS.md).
- Lift: `uv run python recomp/gen.py --exefs game/exefs --jobs 8` → ~2.5 min, 887 MB of C: "one `void f_<addr>(Cpu *c)` per guest function plus a sorted address table, layout.h, patches.h" (recomp/README.md).
- Compile: `uv run tools/build/build.py` → ninja → clang -O1 LIGHT_PASSES → `mkwgame.so`/`.dll` + runtime `mkw` (tools/build/README.md).
- Shaders: `tools/shaders/extract.py` + `translate.py` → SM86 SASS → GLSL → shaderc → SPIR-V; keyed by 32-byte hash of control block+code; output `spirv/<key>.{glsl,spv,res.json}`, `shaders.pack`, `pipeline-pairs.bin` (ARCHITECTURE.md §1).
- Setup state machine: tools/prepare/prepare.py, one event/line, each step writes key to setup-state.json → resumable (ARCHITECTURE.md §1).
- Boot: claim guest address space at fixed `0x7000000000` (guest ptr == host ptr), load modules, bind imports (observer > HOST_OVERRIDE > module def > weak=0 > fatal stub), run `nn::init::Start` on a guest thread (ARCHITECTURE.md §2; recomp/layout.py).
- Runtime: NVN2 API reimplemented over Vulkan — front end records ops into host op log on game thread; Vulkan back end replays on own threads; no GPU emulation below NVN2 (ARCHITECTURE.md §4-5).

## Toolchain
- CPU lifter: AArch64→C from totk-pc-recomp @ c3b9a4e (MIT, LICENSE.totk-pc-recomp), extended to ARMv8.1-8.3: LSE/CAS/LDAPR; RETAA/RETAB→ret; PAC/AUT/XPAC→identity; MTE tags→0 (README Design decisions; recomp/README.md).
- recomp/ files: nso.py (LZ4/MOD0), module.py (fn seeds from .eh_frame_hdr+syms+relocs), lifter.py, simd_c.py (NEON/FP), flags.py/regs.py (NZCV locals), jumptables.py, patches.py (spin loops + addr patches), versions.py (by main build-id).
- Shaders: sm86/spec builds encoding spec from NVIDIA nvdisasm/ptxas at setup (never shipped); Python translator sm86/translate, C port sm86/native used by player setup (sm86/README.md).
- Build/distro: clang+lld+ninja; uv for Python; llvm-mingw for Windows cross; zig 0.17.1 + portable CPython shipped in dist; PGO via tools/build/pgo.py; sysroot = SteamRT sniper glibc 2.31 (tools/build/README.md).
- Analysis: tools/analisis/bin/bindb.py + q.py (executable DB: callers/callees/strings/vtables), disasm.py, Ghidra 12.2+pyghidra as tool only (docs/project/research.md sources table).

## Verification
- No byte match; parity = runtime: rendering checked vs console screenshot (tools/imagen/vsref.py, "final screen image … never an intermediate pass"); frame-capture replay: MKW_CAPTURE=1 → `mkw --replay DIR` → one PNG per present, diffed (tools/test/replay.sh, replay_cpu.sh on lavapipe+validation) (AGENTS.md, CONTRIBUTING.md).
- Lifter correctness: `tools/cpu/lift_diff.py` compares lifted C vs Unicorn; lift_coverage.py censuses un liftable encodings; spin_waits.py finds spin loops (117/97/96 by version) for patches-mkw*.txt.
- Shader translator: flow_check.py on all 11 561 programs off-GPU before any GPU run (broken loop hangs desktop GPU); glsl_hash.py proves refactor changes no output (AGENTS.md).
- Perf: A/B inside ONE run (MKW_AB + tools/run/ab.py) — two runs differ up to 12 ms/frame; fixed MKW_FPS=60 for comparison (CONTRIBUTING.md).
- `build/mkw --selftest`, --probe-* (runtime/probes); tests mirror source tree (tests/runtime/sdk/fs/test_nup.py), commit-msg hook demands test or `No-test:` line.

## Layout & conventions
- Every folder has README.md naming each file; updated in same commit; `tools/docs/check.py` enforces (pre-commit+CI).
- Generated C/SPIR-V only in `build/`, never git; pre-commit hook (tools/git) refuses GENERATED_MARKER `MKW_RECOMP_…`; install `git config core.hooksPath tools/git`.
- Patch sets in recomp/patches-mkw*.txt: named groups (spin, zstd, output, shadow, lan, camera, display/aspect, uiproj, seed, logic-hz) of address-keyed instruction patches + bl-to-patch-page sites; patches.h carries patch-file SHA-256; build.py refuses mismatched generated C (recomp/README.md).
- docs/project/: research.md (sources+measurements), roadmap.md, performance.md; docs/logic-hz/ = crowdsourced 1/60s-step batches for frame-rate independence.
- Runtime dirs: runtime/{cpu,core,sdk,audio,input,gfx/nvn,gfx/vk,platform,vr,plugin,ui,probes}; plugin API = single header runtime/plugin/mkw_plugin.h; mods = romfs/exefs(.ips/.pchtxt)/plugin zips, code-patching mods trigger rebuild.
- Conventions: C runtime (C++ only for ImGui/VMA), Python via uv + ruff; Conventional Commits; player settings get a row in runtime/core/base/cfg.c (tools/git/cfg_rows.py checks).

## Threads & timing
- Kernel: one guest thread = one host thread, own Cpu + 256 MiB stack; 6 virtual cores, held while running guest code, released at waits/sleeps/yields; preemption checkpoint in rt_dispatch (ARCHITECTURE.md §3).
- Indirect calls: rt_dispatch flat table, one entry per guest instruction slot; loop back-edges carry `__asm__ volatile("" ::: "memory")` compiler barrier or clang hoists spinning loads (recomp/README.md).
- Pacing: presents counted as game time in 60 Hz ticks; MKW_FPS sets interval; fps_auto picks 1-4 from measured frame time; frame_jit starts frames late; >60 fps logic work (logic-hz) rewrites 1/60 constants at N Hz.
- GPU: game ≤1 frame ahead (present N waits replay of N-1); back-end thread zoo: vk replay/chunks/recorder/submit/completion/present/shadow/pipe workers (ARCHITECTURE.md §5).
- Memory: written pages tracked (mem_written_pages) for re-upload; read traps deliver GPU write-back on touch (runtime/core/memory).

## Gotchas & constraints
- Hard rules (AGENTS.md): NO emulation (no interpreter/JIT, nothing below NVN2); no game code/assets/keys/derived files in git; no key-taking formats (NSP/XCI/NCA) or tools (NSTool/hactool); no online-service code (NPLN/matchmaking/relays — goes to separate repo e.g. MKWMP); console behavior = default; "fix, don't disable"; nothing serial on game/replay threads.
- Licenses: code only from MIT-compatible with source+commit cited; from GPL (eden-nx2, oboromi, Eglantine) "ideas only, never code" (CONTRIBUTING.md).
- Patch-page host fns may write only x0-x18: lifted callers keep x19-x28 in C locals, writes lost → frame-0 crash (lhz120gc1, recomp/README.md).
- A comment in runtime/cpu rebuilds the whole game (header dependency) (AGENTS.md).
- AI-assist allowed but must be declared; README says project itself was Claude-written under human direction, 489 commits in ~10 days.

## Boot & runtime detail (ARCHITECTURE.md §2,4-7)
- rt_boot(): check main.npdm (priority/core/stack) → prewarm thread → load native mod plugins → decompress segments into guest memory + relocations + seal data → register host overrides + seal dispatch table → open window → nn::init::Start on guest thread.
- NVN objects live INSIDE the game's own structs (nvn/api/nvn_obj.h static-asserts each fits); textures carry a `serial` because game copies objects by value.
- Command buffer = host op log of {op,size}+payloads (SET_RT, BIND_PROGRAM, BIND_UBO, DRAW, DISPATCH, copies, barriers, events); game command memory only counted, never written.
- Submit resolves deferred handles (pointers into game arrays), holds submits on unmet WAIT_EVENT across the two queues (nvn_qorder), returns fence; nvnSyncWait blocks vs back-end fence.
- Submission cut into parts every 64 draws or 2 ms so GPU starts early; only last part signals completion.
- Memory: NVN pools = Vulkan buffers; shadow copy per dirty-page generation; VRAM mirror on discrete GPUs; write-back on fence pass (MKW_WB_ORDER); read traps (mem_trap) deliver GPU writes when game touches page.
- Textures: CPU deswizzle + staging; ASTC native / compute-decoded / BC7; sparse via MapVirtual; lock order tex_lock > slots_lock > view_lock.
- Pipelines: graphics pipeline libraries cached by state-key part, linked fast; monolithic rebuilt in bg; draw skipped while pipeline not ready.
- Capture format: zstd stream of records (pages, pool init, mappings, registrations, submits, presents) → replay writes PNGs (runtime/gfx/cap/).
- Diagnostics: MKW_TRACE=perf, MKW_DUMP (frame PNG), MKW_GPU_SIM (fake N ms/1000-draws GPU to isolate CPU cost), flight recorder (runtime/core/diag).
- Pacing detail: presents counted as game time in 60 Hz ticks; `fps_auto` interval 1-4 from measured frame time; frame_jit delays acquire (runtime/core/).
- i18n: gettext .po per language in i18n/; PRs edit only mkw.pot + runtime/gfx/nvn/host/ui_text.h, never .po files (always conflict) (CONTRIBUTING.md Translations).
- RecompLauncher integration: recompilauncher.json manifest, Easy Setup, title-ID prefix 0400C3F00006E000 verified badge (tools/build/README.md).
- Game versions keyed by exefs/main build id (recomp/versions.py); 1.9.0 changed only `main` — sdk/subsdk0/subsdk1/rtld identical to 1.8.0 (recomp/README.md).
- Engine ID'd from strings: sead/agl/gsys/phive/havok hknp/ainb/gyml; shaders *.Nin_Ounce_NVN2.bfsha.zs; 68% of romfs zstd'd (docs/project/research.md).

## Numbers
- main: 42 MB text, 1 289 imports (nn::audio 234, nn::os 127…), 151 exports; sdk 7.8 MB text, 27 427 exports; NVN2 name table: 699 fns, 529 shared with NVN1 (docs/project/research.md).
- Dump: exefs 40 MB + romfs 23 GB, 205 781 files; 11 561 shader programs; 887 MB generated C; build ~7 min; ~30 GB free needed.
- ARMv8.3 instruction counts (eden-nx2): RETAA/B 114 767, LDAPR 37 560, LSE 24 718, CAS 6 640.
