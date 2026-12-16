---
name: project-restore
description: "Mines a pi agent session .jsonl transcript and produces a continuation report in the context-compact format so a fresh agent can resume cold. The project-restore prompt's subagent loads it via `zskill -a get -i project-restore`; also use directly when asked to restore or resume state from a session file."
trigger: project-restore
---

# Project Restore — session transcript → continuation report

You are given the path to one pi session `.jsonl` file. Extract its complete working state and emit a continuation report in the exact format of §4. A main agent that has seen none of the session must be able to continue the work from your report alone.

## 1. Hard rules

1. Never `read`/`cat` the whole session file — transcripts run to megabytes and are mostly noise (thinking blocks, tool results, system prompts). Use the phase recipes in §3.
2. This is a read-only job: do not modify, create, or delete any file — not the session file, not project source, not scratch files. Your only output is the report text in your final message.
3. Your final message IS the report: the full §4 template, all sections, same order, starting directly at `## Goal`. Emit NO text at any other time — no narration between tool calls, no "composing now" line, no title, no closing commentary. The only text you emit in the whole run is the report itself.
4. Synthesize, don't transcribe: extract incrementally, take notes per phase, write the report from your notes.
5. Verified vs claimed: an outcome counts as Done only with confirming evidence in the transcript (test output, log line, pid, diff, commit sha).

## 2. Session file anatomy

One JSON object per line (schema v3). `.type` values: `session` (header: `id`, `timestamp`, `cwd` = the project root), `model_change` / `thinking_level_change` (noise), `compaction` (`{summary, tokensBefore, firstKeptEntryId}` — a markdown summary of everything before that line), `message`.

`.message.role` values: `system` (a string: the full system prompt — skip entirely) · `user` (text/image parts — the human instructions; read in full) · `assistant` (parts: `thinking` — skip, `text` — narration, `toolCall {id,name,arguments}`) · `toolResult` (`{toolName, toolCallId, content[].text, isError, details}` — sample: errors, subagent results, the tail).

toolCall argument shapes: `bash` → `{command}`; `read` → `{path,…}`; `write` → `{path,content}`; `edit` → `{path,edits}`; `subagent` → `{role,task}`. A subagent's toolResult `details` carries `{status, truncated, report, reportFile, turns, toolCalls}`. `assistant.stopReason` ∈ `toolUse | stop | aborted`; `errorMessage` marks aborted turns.

## 3. Mining procedure

**Turn budget: ≤ 12 tool calls total, including the `zskill` fetch that loaded this skill** (a typical run uses 8–10). One phase = ONE bash call: batch every recipe of a phase into a single call separated by `echo '=== NAME ==='` markers. Never split a phase across calls. If a phase's output hits your cap, continue it ONCE from where it stopped — a non-overlapping timestamp filter or `sed -n` window — never a re-fetch from the start with a different cap. If the budget is nearly spent, stop fetching and compose the report from what you have; note any gap in Critical Context.

Let `F` be the session file path. Every recipe is verified.

### Phase 1 — Triage (1 call)

```bash
ls -la "$F"; wc -lc "$F"
jq -r '.type' "$F" | sort | uniq -c
jq -c 'select(.type=="session")' "$F"
grep -n '"type":"compaction"' "$F" | cut -d: -f1
```

File missing / empty / unparseable → say so plainly in your first line and stop; never guess a state. Record `cwd` (project root), session id, start time, compaction position.

### Phase 2 — Compaction summary (1 call)

```bash
jq -r 'select(.type=="compaction") | .summary' "$F"
```

Read in full — it is a prior state report in the same shape as your output; everything before that line is summarized there, everything after is raw. No compaction entry is normal for a short session: note it and move on.

### Phase 3 — User turns (1 call)

```bash
jq -r 'select(.type=="message" and .message.role=="user") | "\n=== \(.timestamp) USER ===\n" + ([.message.content[]? | select(.type=="text") | .text] | join("\n"))' "$F"
```

These define the goal, the constraints, and every correction the user made. Long sessions can exceed your output cap: if truncated, continue ONCE from the last user message you saw (timestamp filter) — never re-fetch from the start. No user turns → malformed/continuation-only file; stop.

### Phase 4 — Tool timeline (1–2 calls)

```bash
jq -r 'select(.type=="message" and .message.role=="assistant") | .timestamp as $t | .message.content[]? | select(.type=="toolCall") | "\($t[11:19]) \(.name) \((.arguments|tostring)[0:80])"' "$F" | head -c 45000
```

If truncated, ONE non-overlapping continuation (`sed -n '<last-line+1>,<end>p'` piped through the same jq), then stop — the tail phase covers what matters most.

### Phase 5 — Outcomes & endgame (1 call)

One batched call with echo markers:

```bash
echo '=== TOOL INVENTORY ==='
jq -r 'select(.type=="message" and .message.role=="assistant") | .message.content[]? | select(.type=="toolCall") | .name' "$F" | sort | uniq -c | sort -rn
echo '=== FILE INVENTORY ==='
jq -r 'select(.type=="message" and .message.role=="assistant") | .message.content[]? | select(.type=="toolCall") | select(.name | ascii_downcase | IN("read","write","edit")) | "\(.name) \(.arguments.path)"' "$F" | sort | uniq -c | sort -rn
echo '=== BASH SIDE-EFFECTS ==='
jq -r 'select(.type=="message" and .message.role=="assistant") | .message.content[]? | select(.type=="toolCall" and .name=="bash") | .arguments.command' "$F" | grep -E '(>>?[^ ]|tee |sed -i|rm |mv |cp |git (commit|push|checkout|apply))' | head -40
echo '=== ERRORS ==='
jq -r 'select(.type=="message" and .message.role=="toolResult" and .isError==true) | "\(.timestamp) \(.message.toolName): \((.message.content[0].text // "")[0:300])"' "$F"
echo '=== ABORTED TURNS ==='
jq -r 'select(.type=="message" and .message.role=="assistant" and .message.errorMessage != null) | "\(.timestamp) ABORTED: \(.message.errorMessage)"' "$F"
echo '=== SUBAGENT RESULTS ==='
jq -r 'select(.type=="message" and .message.role=="toolResult" and .message.toolName=="subagent") | "\(.timestamp) \((.message.details // {}).status) truncated=\((.message.details // {}).truncated) reportFile=\((.message.details // {}).reportFile // "-")"' "$F"
echo '=== TAIL ==='
tail -50 "$F" | jq -c '{t:.timestamp, role:.message.role, stop:.message.stopReason, tools:[.message.content[]?|select(.type=="toolCall")|.name], text:([.message.content[]?|select(.type=="text")|.text]|join(" ")|.[0:200])}'
echo '=== LAST USER MESSAGE ==='
jq -r 'select(.type=="message" and .message.role=="user") | "\(.timestamp) \(.message.content[0].text)"' "$F" | tail -1
```

Build Done from verified outcomes (what changed + the evidence). Errors/aborts → Blocked / In Progress. The tail + last user message = the exact interruption point: if the final turn has `stopReason: aborted`, an `errorMessage`, text that ends mid-sentence, or the file stops after a toolCall with no matching toolResult — the session died mid-turn: say so explicitly with the last command and its partial result.

### Phase 6 — Narration deep-dive (optional, ≤ 2 calls total)

```bash
jq -r 'select(.type=="message" and .message.role=="assistant" and .timestamp >= "<ISO>" and .timestamp <= "<ISO>") | .message.content[]? | select(.type=="text") | .text' "$F" | head -c 8000
```

Use ONLY to fill a story gap phases 1–5 left (e.g. around an abort the tail doesn't explain). Always filter by timestamp window; never skim narration across the whole file. Huge files (> ~2000 lines or > 5 MB): skip this phase entirely unless a phase 5 result is inexplicable.

### Phase 7 — Live-drift check (optional, ≤ 2 calls total)

The report will cite live state the session touched (servers, PRs, mounts, repos). Verify EXISTENCE/STATE ONLY — one batched call: `curl -s -m 5 <endpoint>/models`, `gh pr view <n> --repo <r> --json state,isDraft,mergeable,headRefOid` when a PR is cited, `ls -d <paths>`. One check per item — never repeat the same check with a different command. Never fetch repo diffs, file contents, or artifact listings beyond existence checks. No network / no gh → note "not verifiable" in Critical Context and move on. Record any drift in Critical Context.

A path containing `/subagent/` is a child session transcript — same procedure; note in the report that it is a subagent session of the parent project in `cwd`.

### jq pitfalls

- `|` binds looser than `or`/`and`: `.name|ascii_downcase=="a" or .name|ascii_downcase=="b"` parses wrongly. Wrap each disjunct in parentheses or use `IN("a","b")`.
- A wall of "Cannot index string" errors means your expression, not the data; jq continues past per-line errors.
- No jq? Fall back to `python3` + `json.loads` per line with the same select/skip logic.

## 4. Report format (exact)

Reproduce this structure verbatim — same headings, same order, same blank-line and separator placement. Fill every section; omit a Progress subsection entirely (heading included) only if genuinely empty. Start directly at `## Goal`.

```markdown
## Goal
<what the session was trying to achieve — the user's objective in one paragraph, including how they framed it>

## Constraints & Preferences
- <bullets: anything that limits the solution space and would cause wasted work if forgotten — user preferences, environment facts, forbidden actions, boot-time-only knobs, tmpfs/log-size warnings, credential handling>

## Progress
### Done
- [x] <concrete, verifiable outcome: what changed AND what confirmed it (test, log line, pid, commit sha). Never "worked on X".>
### In Progress
- [ ] <mid-flight work with enough detail to resume without re-reading code: the exact last command, its partial output, current file/build state>
### Blocked
- [ ] <what is stuck and the actual error/symptom; include what was already tried and failed, explicitly, so it is not retried>

## Key Decisions
- <choice + why, especially ones a future session might otherwise redo differently>

## Next Steps
1. <ordered, concrete actions. Each step's inputs — paths, commands, state it depends on — must already appear in this report; a cold reader must be able to execute them without opening the session file>

## Critical Context
- <non-obvious facts a fresh session needs: root causes found, gotchas, hypotheses ruled out, live state (pids, ports, URLs, paths, credential locations), and the project root: <cwd from the session header>>

---

**Turn Context (split turn):**

## Original Request
<the user instruction that opened the final turn, near-verbatim — the exact ask the session died on>

## Progress So Far
<what the final turn accomplished, grouped by workstream with bold sub-headers (**workstream name**) and bullets under each — the precise state at the moment the session ended>

## Context Needed to Continue
- <bullets: live state the final turn established, artifact paths, open threads, anything Next Steps depends on>

<read-files>
<absolute path of every file the session read, one per line — from read toolCalls, plus files clearly read via bash (cat/less/head); best effort>
</read-files>

<modified-files>
<absolute path of every file the session created or modified, one per line — from write/edit toolCalls plus shell writes; best effort>
</modified-files>
```

Rules:

- First half (Goal → Critical Context): session-level state, as `project-compact` would have written it at session end. If a compaction summary exists, fold it in — merge, don't duplicate.
- Second half (Turn Context): turn-level state at the interruption. Original Request = the last user instruction; Progress So Far = what the final turn did after it; Context Needed to Continue = what only the final turn established.
- Cold-reader bar: every Next Step executable with zero access to the session file — real commands, absolute paths, pids, ports, numbers, shas. Unverified claims say so. The interruption point is explicit when the session ended mid-turn. Decisions appear with rationale, not as open questions — unless the transcript shows they were unresolved.
- Length: as long as the state requires (typically 100–400 lines); never paste raw transcript.
- Your final message is the sole deliverable — no scratch files, no side artifacts. If the report approaches the output limit, tighten prose (never drop a section or a concrete fact); the main agent re-delegates a report that arrives cut off.

## 5. Failure modes

| situation | action |
|---|---|
| file missing / empty / not JSONL | say so plainly in the first line of your final message; stop; do not invent a state |
| no `compaction` entry | normal for short sessions — summarize from scratch (§3 phase 2) |
| no user turns | report a malformed/continuation-only file; stop |
| jq missing | python3 `json.loads` fallback per line, same select/skip logic |
| final turn aborted / cut off | flag it prominently in Turn Context; never present an interrupted action as completed |
| report would overflow one message | tighten prose, never drop sections or concrete facts; the main agent re-delegates a cut-off report |
| turn budget nearly spent | stop fetching; compose from what you have; note gaps in Critical Context |
