# Photo adjustments: the "Edit photo…" dialog

Pliego's version of FotoLibro's **Editar imagen** (ui-reference §3): colour correction, effects, border, shadow,
rotate/flip, with a large live preview. No format change: everything is written to keys format 1.0 already has
(project-format §5.1 `border`, `shadow`; §5.2 `adjust`, `effect`, `turn`, `flip`; maths in §9.5, ADR-018).

## 1. Opening it

| how | notes |
|---|---|
| **Edit photo…** in Properties → Photo (single frame) | under the zoom slider, next to a summary such as "Adjusted: brightness +25, saturation −40, sepia" ("No colour changes" when there is none) |
| **Edit N photos…** in Properties with several frames selected | section "Photo colours"; the summary says "Different on each photo" when they differ |
| **E** | the selected photo frame(s), or the frame in crop mode |
| **double-click twice** | the first double-click on a photo still enters crop mode ("move the photo in its frame", editor.md §11.5, unchanged); a double-click **in crop mode on that photo** opens the dialog. The crop hint bar says so and has an **Edit photo…** button |

Empty frames and items that are not photo frames are ignored. Read-only windows cannot open it.

## 2. The dialog

- **Preview** (left, about 560 × 460 px): the first photo with its frame, crop, turn, flip, mask, border, overlay and
  shadow, drawn by the real renderer (`render/renderer.js` `drawElement`, ADR-009), unrotated, on white. While a
  slider is dragged it is drawn from a proxy of the picture (half the preview size, cached) at most once per
  animation frame; on release, or after a typed value, it is drawn again from the full preview bitmap (requested
  from the image store at the size the preview needs). Adjustments are point operations (§9.5), so the proxy shows
  the same colours. Measured on the bookA book: 32 ms per dragged frame in headless Edge.
- **Colour:** Brightness, Contrast, Saturation (−100…+100) and Red, Green, Blue (−255…+255, the additive 8-bit
  offsets of ADR-018), each a slider and a number field (double-click a slider for 0). The colour balance keys
  (`cyan_red`, `magenta_green`, `yellow_blue`) have no slider (FotoLibro's values are not mapped onto them yet,
  format §8.1); they are kept as they are.
- **Auto** suggests Brightness and Contrast only (`photo-adjust.js` `autoLevels`): the luminance histogram of the
  picture (after the Red/Green/Blue offsets) gives the median and the 0.5 % / 99.5 % levels; Brightness (a gamma)
  moves the median to mid-grey, then Contrast (about 0.5) stretches the range as far as it goes without clipping
  either end. Limits: Brightness ±60, Contrast 0…+60. The sliders move; nothing new is stored.
- **Effect:** Normal, Black & white, Sepia, Negative (`effect`).
- **Border:** width in mm (slider 0–20, field up to 200) and colour; 0 removes it. A frame with a mask draws no
  border (format §5.1); the dialog says so.
- **Shadow:** on/off and a size s (0.5–10 mm), written as `{x: s/2, y: s/2, blur: s, color}`; the colour of an
  existing shadow is kept, a new one is `#00000080`. An existing shadow shows its blur as the size.
- **Rotate and flip:** the same maths as the Photo section's buttons (`transform.js` `rotatePhoto`, `flipPhoto`,
  focus included), recorded as clicks and applied on Apply.
- **Reset:** colour sliders back to 0, effect Normal, rotate/flip clicks dropped. Border and shadow keep what the
  dialog shows (they are part of the frame's look, not the photo's colours; change them by hand).
- **Cancel** (Esc, ×, a click outside): nothing changes. **Apply** (Ctrl+Enter): one undo step, "Edit photo" or
  "Edit N photos". Nothing changes on the page while the dialog is open.

## 3. Several photos

The dialog shows the values of the **first** photo (the primary selection, the last one clicked) and edits
**only the fields you touch**: each slider, the effect, the border, the shadow and every rotate/flip click are
tracked separately, and Apply writes those to every selected photo. Everything else stays as each photo has it.
Example: photo A has contrast +30, photo B saturation +40 and black & white; moving Brightness to 12 gives both
brightness 12 and nothing else changes. Reason: "make these warmer/brighter" is the common case, and overwriting
each photo's own settings with the first one's would destroy work the user cannot see in the dialog. Reset counts
as touching every colour slider and the effect, so it resets them on all photos. A photo whose values already equal
the result is not changed (its file is not saved).

## 4. Baked photos (format §6.4, editor.md §4.8)

An imported photo drawn as FotoLibro's raster (`render: baked`, e.g. 2023 `s25` e1136, "FotoLibro contrast
setting") cannot be re-baked by Pliego, so an adjustment turns it **live**:

- Opening the dialog on a baked photo (or a selection containing one) asks **"Change this item?"** first (the same
  question as every other non-move edit; "Don't ask again for this book" works). Cancel = no dialog.
- The dialog then previews the live drawing and notes that FotoLibro's settings it could not redo are not in it.
- Apply writes the changes and `render: live` (the writer's default, so the key disappears from the YAML) and
  keeps `baked`, so "revert to imported look" stays possible. The imported `adjust` red/green/blue offsets stay.
- Apply without a real change (or Cancel) leaves the photo baked and its file untouched.

Checked on a scratch copy of 2023: e1136 `adjust: {red: 43, green: 43, blue: 43}`, `render: baked` became
`adjust: {contrast: 15, red: 43, green: 43, blue: 43}` with `baked: {file: import/baked/e1136.png, …}` kept and no
`render:` line; only `spreads/s25.yaml` changed.

## 5. Export

There is one renderer: the export draws the same `drawElement` → `adjusted()` → `drawPicture` path at print size.
Check (bookA, scratch copy): e176 with brightness +25, saturation −40, sepia; the mean colour of the central 16 % of
the frame was (204.45, 189.07, 149.68) in the dialog preview and (204.21, 188.71, 149.37) in the exported
`01_s01.png` (FotoPrix preset, 300 dpi, mode scale): less than 0.4 levels apart.

## 6. Code

| file | role |
|---|---|
| `web/js/editor/photo-adjust.js` | pure: draft, changed-field tracking, `applyChanges` / `applyToAll` (incl. the baked rule), Reset, Auto (`histogram`, `autoLevels`), the Properties `summary` |
| `web/js/editor/photo-dialog.js` | the dialog (`openPhotoDialog`) and the Properties rows (`renderAdjustRows`) |
| `editor.js` `editPhoto(ids)` | entry point: picks the frames (primary first), asks the baked question, leaves crop mode, opens the dialog |
| `handles.js` `dblclick`, `keys.js` (E), `frame-tools.js`, `ui/inspector.js` (multi-selection) | the ways in |
| `web/test/photo-adjust-test.js` | webtest: §9.5 at the extremes, apply/multi/Reset/baked, one undo step through History, Auto, render colour |

The colour maths (`render/adjust.js`) is unchanged.
