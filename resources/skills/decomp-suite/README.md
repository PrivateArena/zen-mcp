<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/readme/banner-dark.svg">
  <img src="docs/readme/banner-light.svg" alt="Game Decompilation, skills for Claude. How a reading is taught. Seven skills: orchestrator, matcher, wall-identifier, helper-recovery, permute, decomp-code-rules, native-platform-porting." width="100%">
</picture>

<div align="center">

*The [Claude Code](https://claude.com/claude-code) skills with which we build byte-matching decompilations of games.*<br>
*They hold our method: how to reconstruct, diagnose, permute, review and merge.*<br>
*Your project brings its own commands and conventions, in its `AGENTS.md`.*

</div>

<div align="center">

<sub>[the skills](#the-skills) &nbsp;·&nbsp; [quick start](#quick-start) &nbsp;·&nbsp; [the project guide's template](.claude/skills/matcher/references/AGENTS-template.md) &nbsp;·&nbsp; [the code rules](.claude/skills/decomp-code-rules/references/rules.md)</sub>

</div>

<br>

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/readme/heading-how-they-fit-dark.svg">
  <img src="docs/readme/heading-how-they-fit-light.svg" alt="How they fit together" width="100%">
</picture>

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/readme/how-they-fit-dark.svg">
  <img src="docs/readme/how-they-fit-light.svg" alt="orchestrator plans the lanes, launches matcher workers and merges. matcher is the working loop for each function; it calls on wall-identifier, helper-recovery, permute and decomp-code-rules. native-platform-porting comes once every byte agrees." width="100%">
</picture>

<a id="the-skills"></a>

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/readme/heading-skills-dark.svg">
  <img src="docs/readme/heading-skills-light.svg" alt="The skills" width="100%">
</picture>

| skill | use it to |
|---|---|
| [`orchestrator`](.claude/skills/orchestrator/SKILL.md) | run a campaign of parallel matcher workers in separate git worktrees, review their results, and merge them through a fixed procedure |
| [`matcher`](.claude/skills/matcher/SKILL.md) | reconstruct and byte-match functions, units, classes, globals and referents; recover lost matches; finish a match to the code rules |
| [`wall-identifier`](.claude/skills/wall-identifier/SKILL.md) | classify a stuck function as an inline/call-set, control-flow, register/schedule or masked/referent wall, and route it to the right lever |
| [`helper-recovery`](.claude/skills/helper-recovery/SKILL.md) | find inline helpers, accessors and macros the compiler expanded, restore them, and apply them at every site |
| [`permute`](.claude/skills/permute/SKILL.md) | run bounded multi-island permuter searches, keep several distinct states, and turn what they reveal into honest source changes |
| [`decomp-code-rules`](.claude/skills/decomp-code-rules/SKILL.md) | write, review or lint reconstructed source; judge fakematches against genuine period idioms; choose a naming and layout style |
| [`native-platform-porting`](.claude/skills/native-platform-porting/SKILL.md) | port the finished source to a modern platform, natively: no emulation, no interpretation |
| [`port-parity-verification`](.claude/skills/port-parity-verification/SKILL.md) | check a port against the original game: converted content, single functions, replaced subsystems, whole-game lockstep, frames and audio |

<a id="quick-start"></a>

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/readme/heading-quick-start-dark.svg">
  <img src="docs/readme/heading-quick-start-light.svg" alt="Quick start" width="100%">
</picture>

```bash
git clone https://github.com/Byrgenwerth-Labs/Game-Decompilation-Skill-For-Claude
mkdir -p ~/.claude/skills
cp -r Game-Decompilation-Skill-For-Claude/.claude/skills/* ~/.claude/skills/   # or your project's .claude/skills/
```

In an empty folder, place your game files, or a `README.md` that points to them, and the original compiler if you have it.
Then start Claude Code there, run `/orchestrator`, and answer its questions.

<table>
<tr>
<td>
<details>
<summary><b>What a decompilation is</b></summary>

<br>

Consider a retro video game as a finished dish—say, a complex chocolate lava cake.

When developers originally made the game, they wrote human-readable source code (the recipe) and ran it through a compiler (the baking process), turning it into raw machine instructions that only hardware like an N64 or PlayStation can execute (the baked cake).

#### Decompilation: Reverse-Engineering the Recipe

**Decompilation** is the process of taking that finished cake, analyzing every bite in a laboratory, and writing down an exact, readable recipe from scratch.

Programmers use disassembly tools like Ghidra to read the raw machine numbers, determine the original logic, and rewrite it into clean, readable code (usually C or C++).

- **The Goal:** Match the original logic so closely that if you run the reconstructed recipe through the original compiler, it produces the exact same binary game file byte-for-byte (known as a "matching decompilation").
- **Famous Examples:** *Super Mario 64*, *The Legend of Zelda: Ocarina of Time*, *The Legend of Zelda: Twilight Princess*

#### Static Recompilation: Translating the Cake Piece by Piece

**Static recompilation** takes a shortcut. Instead of figuring out *what the recipe meant* in human terms, automated software translates the old machine instructions directly into new machine instructions for a modern PC.

- It does not yield clean, readable source code with variables named `player_health` or `spawn_enemy()`.
- Instead, it generates a massive wall of low-level instructions that essentially says: *"Where the N64 chip modified register $a0, modify this modern x86 variable."*
- **The Goal:** Speed and compatibility. It gets the game running natively on modern hardware without the performance overhead of a traditional emulator

#### How They Compare

| **Feature**              | **Decompilation**                             | **Static Recompilation**                         |
| ------------------------ | --------------------------------------------- | ------------------------------------------------ |
| **Output**               | Human-readable source code (a real recipe)    | Translated machine logic (automated translation) |
| **Moddability**          | Total freedom (add new levels, physics, AI)   | Limited (hard to modify code you cannot read)     |
| **Platform Portability** | Compiles to anything: PC, Switch, Mac, phones | Ties closely to the recompiler toolchain         |

</details>
</td>
</tr>
<tr>
<td>
<details>
<summary><b>Why decompile, and when to recompile</b></summary>

<br>

While static recompilation gets a game up and running natively quicker, full decompilation remains the gold standard for long-term preservation and deep modification:

1. **True Modernization (Beyond Resolution):**

   A recompiled game often pulls off 4K and 60fps, but performance is not as good as it would be coming from a proper decompilation, and many modernizations often remain difficult or impossible.

2. **Deeper, Bug-Free Modding:**

   In a recompiled game, tweaking gameplay requires patching raw assembly or memory offsets—easy to crash. In a decompiled project, a modder can open `player.c`, change a line like `jump_force = 12.0f;`, add entirely new items, rewrite boss AI, or stitch together custom levels with seamless new mechanics.

3. **Total Portability Across Architectures:**

   Once clean C code exists, it can be compiled for virtually any platform that has a C compiler. You can run the game on Windows, macOS, Linux, Android, a modern handheld like the Steam Deck, a jailbroken Nintendo Switch, or even a microcontroller or smart refrigerator.

4. **Preserving Development History:**

   Decompilations often reveal unused levels, discarded assets, forgotten developer comments, and insights into how legendary studios solved impossible hardware constraints 25 years ago. It transforms a locked black box back into living software history.

5. **Community contribution:**

   Successfully decompiling one game will dramatically improve the ease and speed with which related (even very loosely, sometimes!) games can be decompiled.

#### When you <u>should</u> recompile

Decompilation takes more time, and more usage, than recompilation by its nature. The more code a game holds, the longer it will take.

In our experience, games of the PS1 and PS2 generations are manageable. Usage is high, and several games a week is out of reach, but these projects can be finished, especially with others to share the work. Our experiments with a Wii game suggest that they belong in this category as well.

Anything of the PS3 and Xbox 360 generation or later will be a <u>long</u> process. These skills will help you there, but they cannot change the amount of code involved: expect months, even with the assistance of an LLM.

</details>
</td>
</tr>
<tr>
<td>
<details>
<summary><b>Using them, and what they need</b></summary>

<br>

Install the skills as shown above. You may also ask Claude to do it for you.

In an empty folder, write a `README.md` that points Claude to your game files, or place the files in the folder itself. If you already have the original compiler, place it there as well. In a new Claude session, run `/orchestrator` and answer its questions.

We recommend asking for a code quality pass from time to time, so that the source stays readable.

Should you want a PC port once every byte matches, run `/native-platform-porting`, and name in the same message any feature you wish to add, such as mouselook or high framerates.

Run `/port-parity-verification` alongside it. A byte match proves the source under the original compiler only, so a port needs checks of its own against the original game.

The skills work well on games of the PSX and N64 era and later. On older systems, results will vary.

Claude picks the skills up from the task ("why won't this function match?"), or you can invoke one directly, for example `/matcher` or `/wall-identifier`.

#### Requirements

The skills assume you already have a matching-decomp toolchain. They do not provide one. Typically that means:

- the original compiler and linker (or an exact equivalent) and the retail binary;
- a split/build setup that can compile individual units and compare them with retail;
- a disassembler or diff tool, and optionally a decompiler, a permuter and objdiff;
- git, since the orchestrator works in worktrees and merges through branches.

#### References

- [`matcher/references/AGENTS-template.md`](.claude/skills/matcher/references/AGENTS-template.md): the
  project-guide template, including the project adapter, scores, workflow and byte gate.
- [`matcher/references/levers.md`](.claude/skills/matcher/references/levers.md): source-shape levers for
  steering codegen honestly.
- [`decomp-code-rules/references/rules.md`](.claude/skills/decomp-code-rules/references/rules.md): the full rule
  catalogue (R1 and up) with examples, tiers and the fakematch table.
- [`decomp-code-rules/references/style-defaults.md`](.claude/skills/decomp-code-rules/references/style-defaults.md):
  default C and C++ naming and layout tables, taken from Quake III Arena and DOOM 3 BFG, for when the original's
  style is unknown.
- [`native-platform-porting/references/timing-and-frame-rate.md`](.claude/skills/native-platform-porting/references/timing-and-frame-rate.md):
  the timing model for a port, and a catalogue of bugs that appear above the original frame rate.
- [`native-platform-porting/references/widescreen.md`](.claude/skills/native-platform-porting/references/widescreen.md):
  a checklist for aspect ratio, field of view, HUD and resolution.
- [`port-parity-verification/references/function-check.md`](.claude/skills/port-parity-verification/references/function-check.md):
  running ported C and the original machine code on the same inputs.
- [`port-parity-verification/references/frame-and-audio.md`](.claude/skills/port-parity-verification/references/frame-and-audio.md):
  reference emulators, image and audio comparison, and finding the draw that went wrong.

The two porting skills draw on methods and lessons published by
[PortPipeline](https://github.com/GeneralAtrox/PortPipeline), [TGP482](https://github.com/TGP482),
[K2XPC](https://github.com/dodoflump/K2XPC) and the [Retro Porting Toolkit](https://retroportingtoolkit.com/docs),
and on lessons from the Downpour port project. We copied no code from them.

</details>
</td>
</tr>
<tr>
<td>
<details open>
<summary><b>What we ask of you</b></summary>

<br>

- **Respect the projects of others.**
  - If you wish to contribute to someone else's project, please ask first. If its authors do not want AI contributions, please do not use their code as the basis of a quick decompilation of your own. It reflects poorly on all of us in the scene.
- **Take the time to learn.**
  - It is easy to let Claude work and watch the progress bar rise. If you do not know how to program, we warmly recommend learning: we have yet to meet anyone who regretted it. For decompilation in particular, https://decomp-academy.dev is a good place to begin.
- **Open your project.**
  - None of this would be necessary had everything been open source from the start. We ask that you do not add to what is closed: put your work on GitHub, so that others may benefit from it.

</details>
</td>
</tr>
<tr>
<td>
<details>
<summary><b>Legal and licence</b></summary>

<br>

This repository contains only methodology. It contains no game code, assets or binaries. Use it with games you
own, and follow the laws and the original developer's terms that apply to you.

Written by [lemiur](https://github.com/lemiur). This work is licensed under [Creative Commons Attribution 4.0 International (CC BY 4.0)](https://creativecommons.org/licenses/by/4.0/).
See [LICENSE](LICENSE) for the full legal text.

</details>
</td>
</tr>
</table>
