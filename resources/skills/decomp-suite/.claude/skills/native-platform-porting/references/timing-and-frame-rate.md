# Timing and high frame rates

Read this before running a port above the original's frame rate.

The examples name games whose ports or patches had to fix that exact bug. They come from the comments and code of the
TGP482 repositories and K2XPC, read in December 2026. They show what to look for. They are not code to copy: some of
those repositories have no licence.

## The model

1. **Tick:** the game's own update runs at the console's rate, with the console's step length. Find the real rate first.
   It may differ per system, and it is not always the display rate. Killzone 2's logic runs at 15 Hz while it draws at
   30.
2. **Snapshot:** keep the last two states of everything that is drawn: transforms, bones, camera, particles, HUD values
   that move.
3. **Draw:** at the display's rate, blend the two snapshots, draw, then put the true state back. Blended values must never
   reach game logic.

Rules for blending:
- Don't blend across a cut: camera changes, teleports, spawns, texture-coordinate jumps.
- Blend everything attached together. A smooth camera with an unsmoothed weapon or arms looks worse than neither.
- Match geometry by identity, not by its place in the batch. Games reorder batches between ticks.
- The picture is up to one tick late. For the camera under a mouse, add the newest input at draw time, and add it to the
  arms and weapon as well.

Keep steps in whole original units where the game counts in them. Call of Duty 3's port steps AI by 17, 17 and 16 ms, so
that 60 steps are exactly one second of whole milliseconds.

## When a system must run every frame

If a system really has to run at the display's rate, convert each operation by its type. `ticks` is the elapsed time in
original ticks (0.5 when drawing at twice the original rate).

| Per-tick operation in the source | Correct form | Wrong form |
|---|---|---|
| fixed step: `x += v` | `x += v * ticks` | unchanged |
| ease toward a target: `x += ( target - x ) * g` | gain `1 - powf( 1 - g, ticks )` | `g * ticks` |
| decay: `v *= f` | `v *= powf( f, ticks )` | `v *= f * ticks` |
| frame counter, "every Nth frame" | count original ticks in an accumulator | count drawn frames |
| random roll per frame | roll once per original tick | roll per drawn frame |
| whole-number step (ms, units) | carry the remainder to the next frame | truncate or round each frame |

## Catalogue of frame-rate bugs

Search the source for each cause. Finding one means searching for all of its kind.

| Cause | What it looks like | Example |
|---|---|---|
| Integer division or truncation reaches zero | something never recharges, turns or advances | Nightfire: gadget recharge is `60 / rate`, so 0 above 60 fps. XIII: a cutscene camera locks above about 162 fps |
| Milliseconds truncated every frame | menus run slow, or stop at very high rates | Splinter Cell: Double Agent menus |
| Milliseconds rounded up every frame | clocks run fast | Saints Row: radio songs end early |
| Small integer overflows | a message shows too briefly or never | Nightfire: a byte counts frames per second and wraps above 255 |
| Ease applied per frame | an effect snaps instead of fading | Double Agent: eye adaptation |
| Rate read once, when the object is created | doors, timers and turns run at the wrong speed later | Nightfire: doors, level timers |
| Fixed loss on every call | movement gets weaker as frames get shorter | XIII: movement stops 2 units short of every contact |
| Threshold on the size of a step | slow movement is thrown away | Far Cry Instincts: moves under 1 mm are skipped |
| Physics constants tuned for one step length | objects fly apart, never come to rest, or doors overshoot | From Russia With Love: contact push. BLACK: rest limits. Saints Row: movers |
| Pose updated less often than it is drawn | jitter | Double Agent: ragdolls |
| Once-per-frame spawns, damage or sounds | too many particles, too much damage, repeated sounds | Far Cry Instincts: emitters. Nightfire: collision damage |
| Script gap that used to fit in one console frame | an event fires early, or twice | From Russia With Love: a helicopter fires before its data is set. Far Cry Instincts: a ladder grabs the player again |
| Fixed pool filled faster than it empties | null pointer or missing effect | Nightfire: animation layers fill above 240 fps |
| Object lives past a cleanup that ran every frame | a new object picks up a freed effect | Nightfire: effect pool |
| Object lives less than one console frame | an effect is almost invisible | Killzone 2: muzzle flash seen for one drawn frame instead of 1/30 s |
| Rare fault with a fixed chance per frame | crashes become common | Killzone 2: a stale skeleton. 8 times the frames is 8 times the chance |
| Clock kept in a `float` | motion turns coarse after hours of play | Red Dead Revolver: clock moved to `double` |
| Movie playback paces the whole game | menus stuck at the movie's rate | Double Agent: background movie in the main menu |

Running the simulation at the original tick rate avoids most of this table. What remains is anything the game does while
drawing, and anything keyed to wall-clock time, so search those two places even with the tick model.

## Cutscenes, movies and audio

- Run cutscenes on whole original ticks. Their physics, animation and audio were lined up by hand at that rate.
- Pace a movie by its own clock. Don't let it hold the game loop.
- Audio completion can drive scripts. If a script waits for a sound to end, its timing depends on the mixer, so tie that
  event to game time in test runs.

## Frame pacing

- Sleep until just before the deadline, then spin or yield for the last 1-2 ms. Compute each deadline from the previous
  one, not from "now", or every late wake-up accumulates. Drop the debt after a long stall.
- Follow the display's vertical blank when the target rate matches it. A timer at 120 Hz on a 144 Hz screen judders.
- Read input as late as possible before the frame that uses it.

## How to test

1. Record one input route at the original tick rate.
2. Replay it at the original rate, 60, 144 and 240 Hz, and uncapped, with every enhancement off.
3. Compare game state after each original tick. All runs must be identical.
4. Repeat with load on the machine, so frames are uneven.
5. For an intermittent fault, count failures: N of M runs before the fix and after it, using a switch in the same build.
   One clean run proves nothing.
