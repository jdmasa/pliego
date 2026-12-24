// Units. Lengths in the format are millimetres, type is in points (format §2).

/** Millimetres per point (1 pt = 1/72 in). */
export const MM_PER_PT = 25.4 / 72;
/** CSS pixels per millimetre at 100 % zoom ("actual size" on a 96-dpi screen). */
export const CSS_PX_PER_MM = 96 / 25.4;
/** Tab stop spacing (format §5.4). */
export const TAB_MM = 12.7;

export const ptToMm = (pt) => pt * MM_PER_PT;
export const mmToPt = (mm) => mm / MM_PER_PT;
/** Pixels at `dpi` for a length in mm, rounded half up (format §9.7). */
export const mmToPx = (mm, dpi) => Math.floor(mm * dpi / 25.4 + 0.5);
export const DEG = Math.PI / 180;
