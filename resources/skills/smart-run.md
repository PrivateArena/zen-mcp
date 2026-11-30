---
name: smart-run
description: "Adopt and tune zen-run (`run.sh` + `run.env`) in ANY project: build/watch/auto-restart dev runner. USE THIS SKILL when a project has no run.sh yet, when its run.env is misbehaving (restart loops, stale binary, orphan process, 'Text file busy', no-Go-files), when asked to make code changes auto-restart like air, or when a watcher must be tuned for a GUI/TUI/daemon. Contains the adoption checklist, the config decision table, the verification protocol and the verified failure-mode table."
framework: "bash"
trigger: run.sh / run.env / smart-run / auto restart / watch rebuild
---

# 🔄 Smart Run — applying `run.sh` (zen-run) to any project

`run.sh` is one bash engine, shared by every project, that **builds → runs → watches
sources → rebuilds and restarts** on change. A project contains **zero runner logic**:
it symlinks `run.sh` to the engine and ships a shell-native `run.env`.

* Engine: `/media/jang/home/Deve/zen-run/zen-run.sh` (`zen-run` is on `PATH`, README next to it)
* Config: `<project>/run.env` (committed) + `<project>/.env` (machine-local, gitignored)
* Keys + defaults: `./run.sh --help` prints the engine's own header

Rules of engagement:

1. **Never edit the engine to fit a project** — express the project in `run.env`.
   The engine is shared by every other live watcher; a project-specific change there
   silently rewrites the behaviour of all of them.
2. **Never kill a watcher you did not start** (other projects run theirs right now).
   `ps -eo pid,etimes,cmd | grep -w run.sh` shows who is watching what.
3. **`--config` before and after every change to `run.env`.** It is the ground truth of
   what the runner will actually do; guessing costs a wasted restart cycle.

---

## 1. Adopt it in one minute

```bash
cd <project>                        # must be a sibling of zen-run/ for the relative link
ln -sfn ../zen-run/zen-run.sh run.sh     # absolute target works from anywhere, too
./run.sh --config                   # defaults: BIN=<dirname> PKG=. watch=on
$EDITOR run.env                     # then re-read: ./run.sh --config
./run.sh --build                    # one clean compile, no run
./run.sh                            # the loop
```

The **symlink is the project detector**: invoked through `<project>/run.sh`, the runner
takes the symlink's directory as the project root and `cd`s there, so `./run.sh` works
from any cwd. Invoked *by name* (`zen-run`) or via `-C` it uses that directory instead.

> ⚠️ `zen-run` (engine by name) from a **subdirectory** silently uses the subdirectory as
> the project: `config loaded: <none>`, `BIN=internal`, and it would build the wrong thing.
> The warning line `⚠️ no run.env in ...` is the tell. Use `./run.sh`, or `zen-run -C <root>`.

---

## 2. Five questions, then the keys

Answer these from the repo (never from memory) — each answer names exactly one key.

| # | Question | Where to look | Key |
|---|---|---|---|
| 1 | Where is `package main`? | `find . -name 'main.go' -not -path './vendor/*'` | `PKG` (default `.` breaks a `cmd/` layout) |
| 2 | What must the binary be called / live where? | `Makefile`, `README`, existing `.gitignore` | `BIN` (+ `RUN_BIN` only for a different run path) |
| 3 | How does it start — flags, subcommand, config file? | `flag.`/`cobra`/`argparse` in the entry point | `RUN_ARGS`, `RUN_REQUIRE`, `RUN_ENV` |
| 4 | Is it long-lived (server, GUI, worker) or one-shot (CLI)? | does `main` block? | long-lived → watch loop; one-shot → `./run.sh --run`, do not watch |
| 5 | Does the **app** write files inside the repo? | grep the writers: `os.WriteFile`, `Create`, `Save`, sqlite/log paths | `RUN_WATCH_INCLUDE_EXT` / `RUN_WATCH_EXCLUDE_*` |

Q5 is the one people skip and the one that bites hardest: a file the app writes that the
watcher also watches = **infinite restart loop** (see §6).

---

## 3. Config cheat sheet

| Key | Default | Use it for |
|---|---|---|
| `BIN` | dirname | binary name, may contain a dir (`bin/foo` — the runner renames `foo.new` into it, so **the dir must exist**: `RUN_PRECHECK='mkdir -p bin'`) |
| `PKG` | `.` | the Go package holding `main` (`./cmd/foo`) |
| `BUILD_TAGS` | – | `go build -tags` (`fts5`) |
| `RUN_ARGS` | – | app args, word list; **quote inside the value**: `"-d 'my dir' -p 8080"` |
| `RUN_ENV` | – | `KEY=VALUE` exported for build **and** app; one pair per line in an array |
| `RUN_PRECHECK` | – | snippet before every build; nonzero aborts (env checks, `mkdir -p bin`) |
| `RUN_REQUIRE` | – | space-separated files that must exist (`config.json`) — fails fast instead of starting a half-configured app |
| `RUN_BUILD_CMD` | `go build` | **escape hatch only** — see the ETXTBSY rule below |
| `RUN_BIN` | `./$BIN` | what actually gets executed (single word: no `node server.js`, use a shim) |
| `WATCH` | `1` | `0` = build + exec in the foreground, no loop |
| `RUN_WATCH_INCLUDE_EXT` | `go mod sum yaml yml toml env` | narrow it if the app writes those types; `env` is what makes `run.env` edits take effect |
| `RUN_WATCH_EXCLUDE_DIR` | `assets tmp npm vendor build node_modules .git` | `! -path "./DIR/*"` → **relative to the root**; a nested dir must be listed in full (`www/db`, `internal/cfg/data`); no match-all-by-name |
| `RUN_WATCH_EXCLUDE_FILE` | – | `! -name PATTERN` → **glob, basename, any depth**; `"yaml"` matches nothing, `"*.yaml"` is correct |
| `RUN_WATCH_EXCLUDE_REGEX` | `_test\.go` | wrapped as `.*FRAG.*`, **split on spaces** → no spaces inside a fragment |
| `RUN_WATCH_DELAY_MS` | `4000` | debounce after a change |
| `RUN_WATCH_POLL_MS` | `1000` | scan interval |
| `RUN_GRACE_MS` | `3000` | SIGTERM→SIGKILL window: must EXCEED the app's own drain/shutdown budget |
| `RUN_DEAD_EXIT_S` | `10` | how long the app may stay dead before the runner quits |
| `RUN_TTY` | `1` | `1` attaches `/dev/tty` so an interactive REPL/TUI keeps the keyboard |

### Precedence (later wins)

1. engine defaults → 2. `zen-run/run.env` → 3. `$XDG_CONFIG_HOME/zen-run/run.env`
→ 4. `./run.env` → 5. `./.env` → 6. **real env vars** → 7. CLI after `--`

Because layer 6 exists, a one-off override never needs a file edit:

```bash
WATCH=0 ./run.sh              # skip the loop
BUILD_TAGS= ./run.sh --build  # drop tags for one build
RUN_ARGS="-verbose" ./run.sh  # replace, not append (use `-- -verbose` to append)
```

`run.env` is **`source`d, not parsed** — real bash, so shell logic *is* the config
mechanism. That is how you get boolean modes and machine-local derivations without
inventing a schema:

```bash
# one switch, no new config keys:  FIXTURE=1 ./run.sh
if [[ "${FIXTURE:-0}" == "1" ]]; then
  RUN_ENV=( HOME=/sandbox HOME_REAL_IGNORED=1 )
fi
FFMPEG_ROOT="${ZEN_CAP_FFMPEG:-$PWD/ffmpeg8}"    # compute, then export CGO_*
export PKG_CONFIG_PATH="$FFMPEG_ROOT/lib/pkgconfig"
```

**Quoting** (`RUN_ARGS`, `RUN_ENV`) — both accept a string or an array and are `eval`'d:

* `RUN_ARGS="-x 'a b'"` → two args, `a b` intact ✅
* `RUN_ARGS="-x a b"` → three args (`a`, `b` split) ⚠️
* `RUN_ARGS=(-x "a b")` → array form, cleanest for several words ✅
* Multi-line values with `\` continuations trip the engine's *"unquoted spaces"* pre-flight
  check (it greps line by line) → **one `KEY=VALUE` per line**, no continuations.
* The pre-flight check only inspects **config files**; a value passed through the real
  environment is not checked at all.

---

## 4. The build step, and why it is `.new` + `mv`

Default build: `go build [-tags T] -o $(basename $BIN).new $PKG` then `mv -f *.new $BIN`.

The rename is load-bearing. Verified on Linux: **opening a running executable for write
fails** (`: > target`, `python3 -c "open(t,'w')"` → `Text file busy` / errno 26) while
*unlink + create*, or a rename over it, always succeeds. `go build -o` and `cc -o` unlink
first, so they survive; `cp`, `cat >`, a bundler or a `make` rule that rewrites in place do
not. Either way, writing the final path directly forfeits atomicity: an interrupted build
leaves half a binary at the path the next start reads from. Therefore:

* ⚠️ `RUN_BUILD_CMD="go build -o bin/foo ./cmd/foo"` — fine for Go (it unlinks first), but
  it loses the atomic swap, and it breaks the moment the step is an in-place writer (`cp`,
  bundlers, `make` rules), or the output directory does not exist yet.
* ✅ Keep the default step (set `BIN`/`PKG`/`BUILD_TAGS`), or make the escape hatch atomic:
  `RUN_BUILD_CMD='go build -o foo.new ./cmd/foo && mv -f foo.new foo'`.
* ✅ Non-Go/no-compile projects: `RUN_BUILD_CMD=true` (a no-op build) + `RUN_BIN=./start`
  where `start` is a shim: `#!/usr/bin/env bash` + `exec node server.js "$@"`.
  `RUN_BIN` is one word, so the shim is how you pass an interpreter's script name.

Two side-effects of the `.new` dance, worth a `.gitignore` line:

* with `BIN=bin/foo` the temp is `./foo.new` at the **root** (not `bin/foo.new`), and the
  failed-build cleanup removes `bin/foo.new` → a failed build leaves `foo.new` behind:
  ignore `/*.new`.
* `bin/` is usually untracked, so a fresh clone has no `bin/` and `mv` fails →
  `RUN_PRECHECK='mkdir -p bin'`.

---

## 5. Verification protocol (do all six, ~1 minute)

| # | Command / action | Expected | Proves |
|---|---|---|---|
| 1 | `./run.sh --config` | every key resolved, `config loaded:` lists the files | the project is found, `BIN`/`PKG`/args right |
| 2 | `./run.sh --build` | `✅ Build complete`, binary at `$BIN` | compile path + output path |
| 3 | `./run.sh &` then `touch <a watched file>` | `🔍 Change detected` → build → `⏹ Stopping` → `🚀 Starting` | watcher sees edits, old process really dies |
| 4 | break the code (`printf 'x\n' > pkg/zz_broken.go`) | `❌ Build failed — keeping the last good binary running`, **same pid still alive**, watcher keeps polling | a typo does not stop the loop |
| 5 | fix it, then append a comment to `run.env` | `♻️ config changed — restarting runner` (not just the app) | config edits self-apply |
| 6 | `kill -TERM <runner pid>` (or Ctrl+C) | `⏹ Stopping …`, no orphan app process left | shutdown is clean |

Notes from running this protocol end-to-end:

* Step 3: `touch` alone triggers a restart — the hash is built from `mtime + path`, not
  content. Handy as a **forced rebuild**: `touch main.go`.
* Step 4 prints a second, misleading `mv: cannot stat '<x>.new'` line — that is a
  *symptom* of the failed build (`set -e` is off inside `if ! do_build`), not a second bug.
* Step 6: `kill -0` the app pid to confirm. Sending **SIGINT to a backgrounded runner from
  a script** does nothing — POSIX makes background jobs ignore SIGINT and a non-interactive
  shell cannot trap an inherited-ignore. In a terminal Ctrl+C works; in a script use TERM.
* Restart latency ≈ `RUN_WATCH_POLL_MS + RUN_WATCH_DELAY_MS`, and **both are rounded up to
  whole seconds** → a value under 1000 buys exactly nothing.
* Never use `pgrep -f 'run.sh'` from inside a command that *contains* that string: it
  matches your own shell. Print the pid you mean, or match a path (`pgrep -f "$PWD/run.sh"`).

---

## 6. Failure modes → fixes (all reproduced)

| Symptom | Cause | Fix |
|---|---|---|
| `no Go files in <root>` | `PKG` unset for a `cmd/<name>/` layout | `PKG=./cmd/<name>` |
| `mv: cannot move 'x.new' to 'bin/x': No such file or directory` | output dir missing (fresh clone) | `RUN_PRECHECK='mkdir -p bin'` |
| `Text file busy` during rebuild | the build step rewrites the running binary in place (`cp`, `cat >`, bundlers) | build to `.new` and `mv -f` onto the target |
| restart every few seconds, no edits | the app writes a watched file (settings json, `*.yaml` cache, sqlite, logs) | drop that ext from `RUN_WATCH_INCLUDE_EXT` **or** exclude the path; narrowing the ext list is the honest fix when the app hot-reloads it itself |
| edit `www/x.yaml`, whole fleet restarts | `yaml` is in the default watch set | `RUN_WATCH_INCLUDE_EXT="go mod sum toml"` |
| `RUN_WATCH_EXCLUDE_FILE=yaml` changes nothing | values are `-name` **globs** | `RUN_WATCH_EXCLUDE_FILE="*.yaml *.yml"` |
| node_modules deep inside a subdir still watched | `_EXCLUDE_DIR` becomes `! -path "./DIR/*"` | list the full relative path of every nested dir |
| app restarts twice, or `address already in use` | two watchers on one project (no lock file) | one runner per project; find it with `ps -eo pid,etimes,cmd \| grep -w run.sh` |
| killed mid-drain / lost in-flight work | `RUN_GRACE_MS` (3 s) < the app's drain budget | `RUN_GRACE_MS` > drain + teardown (e.g. 10 s drain → 15000) |
| window closed, watcher keeps spinning; or a CLI exits at once and the loop quits | the runner quits `RUN_DEAD_EXIT_S` after the app dies | intended for GUI ("close the window = stop"); for one-shot CLIs use `./run.sh --run` instead of the loop |
| old config still in effect after editing `run.env` | config files were edited but the loop only rebuilt the app | check `--config`; the runner re-execs itself only when the *hash* of the loaded files changes |
| `⚠️ these values contain unquoted spaces` | multi-word value on one line (or a `\` continuation) | array form, one `KEY=VALUE` per line |
| app starts but reads the wrong `config.json` | the runner `cd`s to the project root; relative paths are root-relative | give paths from the root, or absolute ones derived from `$PWD` inside `run.env` |

---

## 7. Worked example: `zen-def` (Gio GUI, `cmd/` layout)

Adopted and verified with the protocol above. `run.env`:

```bash
BIN=bin/zen-def          # same output path as `make bin` (BIN may hold a directory)
PKG=./cmd/zen-def        # root has no main package — the #1 adoption bug
RUN_PRECHECK='mkdir -p bin'   # bin/ is untracked; the rename target must exist
RUN_ARGS=""              # a Gio window takes no flags → nothing to append, nothing after --

if [[ "${FIXTURE:-0}" == "1" ]]; then      # FIXTURE=1 ./run.sh  →  sandboxed desktop
  RUN_ENV=(            # one pair per line: the pre-flight check greps line by line
    "ZENDEF_ROOT=$PWD/testdata/root-fixture"
    HOME=/home/user    # ZENDEF_ROOT prefixes every path the Env hands out
    XDG_CONFIG_HOME=
    XDG_DATA_HOME=
    XDG_DATA_DIRS=/usr/local/share:/usr/share
    XDG_CURRENT_DESKTOP=XFCE
  )
fi

RUN_WATCH_DELAY_MS=1500  # a restart = window close+open, so a save burst = one restart
RUN_WATCH_POLL_MS=1000   # latency ≈ poll+delay; both round up to seconds
RUN_DEAD_EXIT_S=3        # closing the window IS how you stop the watcher
RUN_GRACE_MS=1500        # SIGTERM handler exits 0 immediately; 3 s default was slack
RUN_WATCH_INCLUDE_EXT="go mod sum env"   # no json: run from the repo the app SAVES
                                         # ./config.json itself → watching json = loop
RUN_WATCH_EXCLUDE_DIR="bin testdata tmp vendor node_modules .git"
```

What each part bought:

* `PKG` — without it `go build .` at the root: `no Go files`.
* `BIN=bin/zen-def` + `mkdir -p bin` — the runner and `make bin` now write the same file,
  and a fresh clone still builds.
* the `FIXTURE` switch — the app writes the *user's real* MIME registry on one click;
  a dev loop that restarts the window under your fingers should run over
  `testdata/root-fixture`, exactly like `make demo-rooted`, without adding a runner concept.
* no `json` in the watch set — verified by running the app: it resolves its settings file
  to the repo's `./config.json` when run from the root, so watching json would make every
  theme click restart the app it was saved from.

---

## 8. Housekeeping

* Commit `run.sh` (the symlink) and `run.env`; gitignore `.env`, the built binary and
  `/*.new` (`bin/` may already be covered by a global ignore — do not rely on it).
* One `run.env` per project, and `--config` output is the documentation: when someone asks
  "how do I run this?", the answer is `./run.sh`, the second answer is `./run.sh --config`.
* CI/hooks: `./run.sh --build` exits nonzero on a failed build; unknown flags exit `2`;
  a missing `RUN_REQUIRE` file exits `1`. `WATCH=0 ./run.sh -- <args>` is the foreground form.
* `zen-mcp`, `zen-webserver`, `zen-cap` are the reference configs (`cat` them): tags,
  CGO/FFmpeg precheck, drain-time grace, and watch-set narrowing respectively.
