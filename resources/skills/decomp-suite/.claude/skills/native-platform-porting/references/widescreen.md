# Widescreen, field of view and resolution

Widening the picture is the easy part. The rest of the game still assumes the original shape. Work through this list with
the original aspect ratio as the reference.

Examples name games whose ports had to handle that case (TGP482 repositories and Retro Porting Toolkit documentation,
read in December 2026).

## Rules

- Optional and off by default. At the original aspect ratio every margin is zero, and output is identical to the port
  without the feature.
- Take the shape from the output window, not from a boot-time flag. The window can change while the game runs.
- Handle 3D play, 2D menus, maps, cutscenes and movies separately. They rarely want the same answer.

## 3D view

- [ ] Widen the horizontal view and keep the vertical one.
- [ ] Scale field of view by the tangent of the half angle, not by the angle.
- [ ] Leave scopes, zooms and scripted cameras at their own field of view unless each has been checked.
- [ ] Widen culling with the camera. Many games test objects against the old screen before the renderer sees them.
- [ ] Extend skies, backdrops and gradients to the new edges.
- [ ] Give the held weapon its own field of view if the user wants one, and move effects attached to it, such as muzzle
      flashes, by the same ratio (Call of Duty 2).

**Find everything else that reads the field of view or aspect ratio.** These use it for something other than drawing, and
should normally keep the original value:

| Consumer | What breaks | Example |
|---|---|---|
| level of detail, draw distance, particle counts | models and effects vanish in front of the player | BLACK |
| camera follow distance | the camera moves closer or further away | Saints Row |
| look speed | aiming gets faster or slower | Call of Duty 3 |
| projected water or ground grids | edges show | Far Cry Instincts: Predator |
| script calls that turn a world position into a screen position | boxes and markers miss their target | XIII |

## 2D and HUD

- [ ] Sort each HUD piece into left, centre or right, and pin it to that edge. With `narrow` as the original share of
      the width, and `anchor` as 0, 0.5 or 1:

      `x' = x * narrow + anchor * spare_width`

- [ ] Fades, letterbox bars and full-screen effects still cover the whole frame. Overlays built from several pieces must
      still meet.
- [ ] Markers placed on the world through the projection are already in the right place. Correct their shape, and don't
      move them again.
- [ ] Anchor a counter by its outer edge, so extra digits grow inward.
- [ ] Menus and movies may stay in the original shape. Check what is drawn beside them.
- [ ] In 2D games, check for screen positions stored in 8 or 9 bits. They wrap to the other side.

## Spawning is gameplay

Some games create and delete objects at the edge of the screen. Widening that line changes which script runs, which slot
an object gets, and which random numbers are used.

- Test spawn changes as gameplay changes, not as drawing changes.
- Leave bosses and scripted encounters on their original timing.
- If ordinary objects spawn early and scripted ones don't, give each pass its own position in the spawn list.

## Higher resolution

- [ ] Look for effect targets with a fixed size, such as 512x512 blur buffers (XIII).
- [ ] Look for screen quads with edges on pixel centres. Scaled up, they leave a gap at the top and left (Far Cry
      Instincts: Predator).
- [ ] Check anything that assumes one buffer pixel per screen pixel: blur widths, outlines, dither patterns.

## Test

- Same scene, same tick, original aspect against wide. Crop the centre of the wide frame and compare it with the
  original frame. Differences there are bugs, apart from HUD pieces moved on purpose.
- Then inspect the wings: pop-in, voids, missing sky, stretched pieces.
- Use dense scenes, large bosses, map screens, a pause menu over play, transitions and loading screens. One good level
  proves little.
- Test one shape narrower than the original, and one very wide (32:9).
