// Crop window math, format §5.2 (normative).
//
// All crop parameters act on the DISPLAYED picture: the source decoded, then EXIF orientation applied
// (done by the server: /display returns upright pixels and media width/height are upright), then `turn`,
// then `flip`. Let that picture be IW × IH px and the box aspect a = w/h.
//   fit: fill    base window = largest window of aspect a centred in the picture
//   fit: contain base window = smallest window of aspect a containing the picture
//   visible window = (bw/zoom) × (bh/zoom), centred on (fx·IW, fy·IH), mapped onto [0,w]×[0,h]
//   with a uniform scale. Areas of the window outside the picture are transparent.

/**
 * Size of the displayed picture after a quarter `turn`.
 * @param {number} w upright width
 * @param {number} h upright height
 * @param {number} turn 0|90|180|270
 * @returns {[number, number]}
 */
export function turnedSize(w, h, turn) {
  return turn === 90 || turn === 270 ? [h, w] : [w, h];
}

/**
 * Visible window in displayed-picture pixels.
 * @param {number} IW displayed picture width
 * @param {number} IH displayed picture height
 * @param {number} w box width (any unit)
 * @param {number} h box height
 * @param {'fill'|'contain'|string} fit
 * @param {number} zoom
 * @param {[number, number]} focus
 * @returns {{x:number, y:number, w:number, h:number}}
 */
export function cropWindow(IW, IH, w, h, fit = 'fill', zoom = 1, focus = [0.5, 0.5]) {
  const a = w / h;
  const pa = IW / IH;
  let bw, bh;
  if (fit === 'contain') {
    if (pa > a) { bw = IW; bh = IW / a; } else { bw = IH * a; bh = IH; }
  } else {
    if (pa > a) { bw = IH * a; bh = IH; } else { bw = IW; bh = IW / a; }
  }
  const z = Math.max(0.05, zoom || 1);
  const vw = bw / z;
  const vh = bh / z;
  const fx = focus?.[0] ?? 0.5;
  const fy = focus?.[1] ?? 0.5;
  return { x: fx * IW - vw / 2, y: fy * IH - vh / 2, w: vw, h: vh };
}

/**
 * Effective resolution of a photo, in dpi: visible window width in source px ÷ (w / 25.4).
 * @param {{w:number,h:number,fit?:string,zoom?:number,focus?:[number,number],turn?:number}} el
 * @param {{width:number,height:number}} media upright size
 * @returns {number|null}
 */
export function effectiveDpi(el, media) {
  if (!media || !media.width || !media.height || !(el.w > 0) || !(el.h > 0)) return null;
  const [IW, IH] = turnedSize(media.width, media.height, el.turn || 0);
  const fit = el.type === 'image' && el.fit === 'stretch' ? 'fill' : el.fit;
  const win = cropWindow(IW, IH, el.w, el.h, fit === 'contain' ? 'contain' : 'fill', el.zoom, el.focus);
  return win.w / (el.w / 25.4);
}
