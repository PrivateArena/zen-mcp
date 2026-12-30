# Comparing frames and audio

Compare pictures and sound only at ticks where the State Digest already matches. Otherwise you are measuring a camera
that has moved.

## Reference emulator

Use the most accurate renderer the emulator has, at the original resolution, with every enhancement, widescreen hack,
texture filter and post effect off. Record its name, version and settings beside each capture.

| console | reference |
|---|---|
| PlayStation | DuckStation, software renderer. Cross-check with Mednafen |
| PlayStation 2 | PCSX2, software renderer |
| Nintendo 64 | ares or ParaLLEl-N64 with an accurate RDP, original VI filter and gamma |
| GameCube / Wii | Dolphin, software renderer |
| Saturn | Mednafen, software renderer |
| Dreamcast | Flycast, per-pixel alpha sorting |
| Xbox | xemu at 1x |
| Xbox 360 | Xenia Canary, Direct3D 12 with the ROV render path, at 1x |
| PlayStation 3 | RPCS3 at 100% resolution scale |
| Game Boy Advance | mGBA, no colour correction or frame blending |

Emulators have faults too. When a difference looks like the emulator's, check a second emulator or a capture from real
hardware before accepting it. Video of real hardware is weak evidence for exact colours, because of compression and
capture settings. It is good evidence for whether something is there at all.

## Capture

- Configure both the emulator and the native port to render at the exact same internal resolution (for example, native 1280x720 for Xbox 360), aspect ratio, and field of view, with asynchronous post-processing, motion blur, or dynamic resolution scaling either locked or matched.
- Dump raw uncompressed RGB framebuffers at matched ticks or named scene checkpoints directly from the backbuffer before OS window composition. Check what the player sees as well: an internal buffer can miss the last effects.
- First compare one static frame. Verify identical resolution, viewport bounds, and color channel ordering (`RGBA` vs `BGRA`) before running any metric.
- Reading the frame back makes the CPU wait for the GPU, which can hide flicker and races. Look at the same scene with
  capture off, and record a video outside the game for flicker.

## Image metrics

Hardware rasterization rules and shader floating-point scheduling prevent bit-exact framebuffer matches across an emulator and a native GPU backend. Use layered image metrics to separate benign 1-LSB rounding noise from genuine graphical glitches. Write the comparison as one C program that reads two raw frames:

1. **Structural Similarity Index (SSIM) or FLIP:** Detects structural anomalies such as missing meshes, broken shadows, wrong blend states, or displaced UI elements. Flag any frame falling below a strict threshold (for example, `SSIM < 0.985`).
2. **Maximum Local Pixel Delta (Block-Pooled L1/L2 Error):** Divide the frame into a grid (such as 16x16 pixel tiles) and compute the mean absolute error per tile. This catches localized glitches (like a single corrupted sprite, missing particle, or Z-fighting polygon) that barely affect the global average across a 720p frame.
3. **Color Histogram / Luminance Drift:** Detects global gamma mismatches, missing fog passes, or broken exposure/bloom resolves.
4. **Flicker:** over 12 frames or so, look for pixels that go A, B, A.

- Set the thresholds from measurements: compare two accurate references, or two emulators, and place the limit just above what they differ by.
- For every flagged frame, write a three-panel composite image: `Emulator Ground Truth | Native Port | Amplified Difference Heatmap`, with the coordinates of the worst tiles. Open it even when the overall score is high.

## Finding the wrong draw

Record the renderer boundary (`native-platform-porting`, step 3), then replay the frame without the game:

- **Record:** the state before the frame, every HAL call with its arguments, each buffer and texture the first time it is
  used (stored once by hash), draws that were skipped and why, and the call site in the game.
- **Replay up to draw N,** and save any render target.
- **Search for the pixel:** compare its colour at the start and the middle of the range, and go into the half where it
  changes. This misses a pixel that changes and then changes back, so when both ends of a range are equal but the result
  is still wrong, step through that range one draw at a time.
- **Cheap signals first:** the number of pixels each draw passed, values that are not finite, and render targets that are
  enabled but never written.
- **Replay old captures with every new build,** against the frozen output of a build known to be good. That catches
  renderer regressions in seconds, with no game running.
- For the GPU's own view, trigger RenderDoc from C through its in-application API (`renderdoc_app.h`) and compare draw
  order, constants, depth and blend state with the emulator's own GPU trace.

## Hardware rendering quirks

- **Half-pixel offset:** Direct3D 9 (and Xbox 360) shifts screen-space coordinates by 0.5 pixels relative to Direct3D 11/12 and Vulkan. Verify that UI quads and post-process passes apply the half-pixel UV/vertex correction.
- **Gamma and sRGB curves:** Xbox 360 uses a custom piecewise-linear gamma ramp that differs from standard PC sRGB. Ensure the native tone-mapping or present shader applies the matching transfer function, and that lookup tables were converted for the same curve.
- **Depth buffer range and precision:** Verify whether the source platform uses reversed-Z (`[1, 0]`) floating-point depth or EDRAM tile resolves, and match the projection matrix and depth comparison functions in the native backend.
- **Shader compilers change exact arithmetic.** A driver may remove a pack and unpack pair, or fold a constant differently. Mark results that must be exact as precise, and test on more than one vendor's GPU.

## Audio

Capture both sides as 16-bit PCM over the same ticks, line them up once at the start, then compare:

- length and drift: a growing delay means a wrong sample rate or clock;
- level overall, and left against right;
- spectrum: low, middle and high bands. A missing filter or reverb shows here;
- gaps: silence of 10 ms or more on one side only;
- clipping on one side only;
- each music, voice and effect bus on its own, by muting the others. A bus whose mute changes nothing is not being
  played.

Log every sound the game starts, with its tick and parameters. When the logs match and the sound doesn't, the fault is in
the mixer. When the logs differ, it is in the game or its content.
