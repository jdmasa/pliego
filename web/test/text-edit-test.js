// In-place text editing checks (docs/text-editing.md): the rich-text model operations, model ↔ DOM, the paste
// sanitiser and the editing session (one result, one undo step).
// Called from test.js: await (await import('./text-edit-test.js')).run(check)

import * as M from '../js/editor/text-model.js';
import { renderDom, readDom, domToOffset, offsetToDom } from '../js/editor/text-edit-dom.js';
import { TextEditSession } from '../js/editor/text-edit.js';
import { History } from '../js/editor/history.js';
import { DocStore } from '../js/editor/doc-store.js';
import { diffChange } from '../js/editor/commands.js';
import { isEditingText } from '../js/render/text.js';

const ST = { font: 'Arial', size: 12, color: '#000000ff', bold: false, italic: false, underline: false, strike: false, highlight: null, letter_spacing: 0 };
const rn = (text, st = {}) => ({ text, ...ST, ...st });
const para = (runs, extra = {}) => ({ align: 'left', list: null, space_before: 0, space_after: 0, indent: { left: 0, right: 0, first: 0 }, style: { ...ST }, runs, ...extra });
const texts = (p) => p.runs.map((r) => r.text).join('|');
const project = { id: 'test', book: { defaults: { font: 'Arial', size: 12, color: '#000000ff' } }, fonts: { faces: [], families: [] } };
const view = { project, s: 3, lhMul: 1, defaults: project.book.defaults };

/** Imported FotoLibro-like text: Komika Text, letter spacing, indents, a WPTools-derived unknown key, a soft break. */
function imported() {
  const k = { font: 'Komika Text', size: 28, color: '#1f3a68ff', letter_spacing: 0.5 };
  return [
    para([rn('Un verano ', k), rn('en', { ...k, color: '#c0392bff', 'x-wp': { cp: 3 } }), rn(' Menorca', k)], { align: 'center', space_after: 6 }),
    para([rn('linea\ndos', { size: 14 })], { indent: { left: 5, right: 0, first: -3 }, align: 'justify' }),
    para([], { style: { ...ST, size: 30 } }),
  ];
}

export async function run(check) {
  // ---------------------------------------------------------------- model operations
  {
    const ps = [para([rn('Hello world')])];
    const b = M.applyStyle(ps, 6, 11, { bold: true });
    check('text edit: style on part of a run splits it', texts(b[0]) === 'Hello |world' && b[0].runs[1].bold === true && b[0].runs[0].bold === false);
    const back = M.applyStyle(b, 0, 11, { bold: false });
    check('text edit: runs with the same style merge again', back[0].runs.length === 1 && back[0].runs[0].text === 'Hello world');
    const red = M.applyStyle(b, 4, 8, { color: '#ff0000ff' });
    check('text edit: style across a run boundary splits both runs', texts(red[0]) === 'Hell|o |wo|rld' && red[0].runs[1].color === '#ff0000ff' && red[0].runs[2].bold && red[0].runs[2].color === '#ff0000ff' && red[0].runs[3].bold && red[0].runs[3].color === '#000000ff');
    check('text edit: a style that is already there changes nothing', M.applyStyle(ps, 0, 5, { bold: false }) === ps || M.applyStyle(ps, 0, 5, { bold: false })[0] === ps[0]);
    const typed = M.insertText(ps, 5, ',', M.styleAt(ps, 5));
    check('text edit: typed text in the same style joins the run', typed.paras[0].runs.length === 1 && typed.paras[0].runs[0].text === 'Hello, world' && typed.pos === 6);
    const bolder = M.insertText(ps, 5, '!', { ...M.styleAt(ps, 5), bold: true });
    check('text edit: typed text in another style gets its own run', texts(bolder.paras[0]) === 'Hello|!| world' && bolder.paras[0].runs[1].bold === true);
    check('text edit: merging keeps runs that are not merged', M.mergeRuns([ps[0].runs[0]])[0] === ps[0].runs[0]);
    const split = M.insertText(ps, 5, '\n', M.styleAt(ps, 5));
    check('text edit: Enter starts a new paragraph with the same paragraph keys', split.paras.length === 2 && texts(split.paras[0]) === 'Hello' && texts(split.paras[1]) === ' world' && split.pos === 6);
    const soft = M.insertText(ps, 5, '\u2028', M.styleAt(ps, 5));
    check('text edit: Shift+Enter is a soft break inside the run', soft.paras.length === 1 && soft.paras[0].runs[0].text === 'Hello\n world');
    const joined = M.deleteRange(split.paras, 5, 6);
    check('text edit: deleting a paragraph break joins the paragraphs', joined.length === 1 && joined[0].runs.length === 1 && joined[0].runs[0].text === 'Hello world');
    const emptied = M.deleteRange([para([rn('abc', { size: 30 })])], 0, 3);
    check('text edit: a paragraph left empty keeps the deleted style', emptied[0].runs.length === 0 && emptied[0].style.size === 30);
    const stale = [para([rn('AB', { bold: true })], { style: { ...ST, bold: true } })];
    const unb = M.applyStyle(stale, 0, 2, { bold: false });
    const fin = M.finishParas(stale, unb);
    check('text edit: an edited paragraph takes the style of most of its text (simple form when unformatted)', fin[0].style.bold === false && fin[0].runs[0].bold === false && M.finishParas(stale, stale) === stale);
    const into = M.insertText(emptied, 0, 'x', M.styleAt(emptied, 0));
    check('text edit: typing in an empty paragraph takes its style', into.paras[0].runs[0].size === 30 && into.paras[0].runs[0].font === 'Arial');
  }

  // ---------------------------------------------------------------- paragraph alignment
  {
    const ps = [para([rn('one')]), para([rn('two')]), para([rn('three')], { align: 'right' })];
    const c = M.setAlign(ps, 1, 5, 'center');
    check('text edit: alignment applies to the paragraphs of the selection only', c[0].align === 'center' && c[1].align === 'center' && c[2] === ps[2]);
    check('text edit: the toolbar shows a common alignment or none', M.alignIn(c, 0, 5) === 'center' && M.alignIn(c, 0, 9) === null);
    const j = M.setAlign(ps, 9, 9, 'justify');
    check('text edit: a caret aligns its own paragraph', j[2].align === 'justify' && j[0] === ps[0] && j[1] === ps[1]);
    const st = M.selectionStyle([para([rn('ab'), rn('cd', { bold: true })])], 0, 4);
    check('text edit: a mixed selection shows mixed bold, a common font', st.bold === null && st.font === 'Arial');
  }

  // ---------------------------------------------------------------- model ↔ DOM
  {
    const ps = imported();
    const root = document.createElement('div');
    document.body.append(root);
    renderDom(root, ps, view);
    const back = readDom(root, ps);
    check('text edit: model → DOM → model gives back the same objects', M.sameParas(back, ps), JSON.stringify(back));
    check('text edit: the DOM has a paragraph per paragraph and a span per run', root.children.length === 3 && root.children[0].querySelectorAll('span').length === 3 && root.children[0].style.textAlign === 'center');
    check('text edit: the DOM text is the model text', root.children[1].textContent === 'linea\ndos' && M.modelText(ps) === 'Un verano en Menorca\nlinea\u2028dos\n');
    let ok = true;
    for (let pos = 0; pos <= M.textLength(ps); pos++) {
      const [n, o] = offsetToDom(root, pos);
      if (domToOffset(root, n, o) !== pos) { ok = false; break; }
    }
    check('text edit: DOM positions and model offsets map both ways', ok);
    // A browser edit (IME) inside one run: only that run changes.
    const span = root.children[0].querySelectorAll('span')[2];
    span.firstChild.nodeValue = ' Menorcas';
    const ime = readDom(root, ps);
    check('text edit: a DOM edit in one run changes only that run', ime[1] === ps[1] && ime[2] === ps[2] && ime[0].runs[0] === ps[0].runs[0] && ime[0].runs[1] === ps[0].runs[1] && ime[0].runs[2].text === ' Menorcas' && ime[0].runs[2].font === 'Komika Text' && ime[0].space_after === 6);
    root.remove();
  }

  // ---------------------------------------------------------------- imported text and a single-character edit
  {
    const ps = imported();
    const pos = 'Un verano e'.length;
    const r = M.insertText(ps, pos, 'x', M.styleAt(ps, pos));
    const p0 = r.paras[0];
    check('text edit: a one-character edit keeps the other paragraphs', r.paras[1] === ps[1] && r.paras[2] === ps[2]);
    check('text edit: a one-character edit keeps the other runs and the unknown keys', p0.runs[0] === ps[0].runs[0] && p0.runs[2] === ps[0].runs[2] && p0.runs[1].text === 'exn' && p0.runs[1]['x-wp'].cp === 3 && p0.runs[1].color === '#c0392bff' && p0.align === 'center' && p0.space_after === 6);
    const d = M.deleteRange(ps, 1, 2);
    check('text edit: a one-character delete keeps indents and soft breaks elsewhere', d[1] === ps[1] && d[1].runs[0].text === 'linea\ndos' && d[0].runs[0].text === 'U verano ' && d[0].runs[0].letter_spacing === 0.5);
  }

  // ---------------------------------------------------------------- paste sanitiser
  {
    const html = '<meta charset="utf-8"><p style="font-size:40px;color:red">Hello <b>bold</b> <span style="font-weight:700;font-family:Comic Sans MS">heavy</span></p><p><i>slanted</i><br>next<script>alert(1)</script></p>';
    const pcs = M.sanitizePaste(html, '');
    check('text edit: paste keeps bold and italic only', pcs.some((p) => p.text === 'bold' && p.bold) && pcs.some((p) => p.text.includes('heavy') && p.bold) && pcs.some((p) => p.text === 'slanted' && p.italic) && !pcs.some((p) => /alert/.test(p.text)) && pcs.every((p) => Object.keys(p).every((k) => ['text', 'bold', 'italic'].includes(k))), JSON.stringify(pcs));
    check('text edit: paste turns blocks into paragraphs and <br> into a soft break', M.piecesText(pcs) === 'Hello bold heavy\nslanted\nnext' && pcs.some((p) => p.text.includes('\u2028')), JSON.stringify(M.piecesText(pcs)));
    const plain = M.sanitizePaste(null, 'a\r\nb\u0007');
    check('text edit: plain text paste: lines become paragraphs, control characters go', plain.length === 1 && plain[0].text === 'a\nb');
    const ps = [para([rn('XY', { font: 'Georgia', size: 20 })])];
    const r = M.insertPieces(ps, 1, pcs, M.styleAt(ps, 1));
    check('text edit: pasted text takes the style where it lands (font, size, colour)', r.paras.length === 2 && r.paras[0].runs.every((x) => x.font === 'Georgia' && x.size === 20) && r.paras[0].runs.some((x) => x.text === 'bold' && x.bold));
    const back = M.sanitizePaste(M.piecesHtml(M.slicePieces(r.paras, 0, 12)), '');
    check('text edit: copy → paste inside Pliego keeps bold', back.some((p) => p.bold && p.text === 'bold'));
  }

  // ---------------------------------------------------------------- the session: one result, one undo step
  {
    const sizer = document.createElement('div');
    sizer.style.cssText = 'position:relative;width:800px;height:400px';
    const scroller = document.createElement('div');
    scroller.append(sizer);
    document.body.append(scroller);
    const ed = {
      project, redraws: 0,
      canvas: { sizer, scroller, pxPerMm: 3, ox: 10, oy: 10, area: () => [0, 0, 200, 100] },
      fontFamilies: async () => [{ family: 'Arial' }, { family: 'Georgia' }],
      ensureFamily: async () => {},
      redraw() { this.redraws++; },
    };
    const el = { type: 'text', id: 'e9', x: 20, y: 10, w: 80, h: 30, rotation: 10, _origin: [0, 0], padding: [0, 0, 0, 0], valign: 'top', line_height: 'normal', text: imported() };
    let calls = 0, result = null;
    const s = new TextEditSession(ed, el, { onDone: (paras) => { calls++; result = paras; } });
    check('text edit: the canvas leaves out the edited text while editing', isEditingText(el));
    check('text edit: the overlay sits over the box with its rotation', s.box.style.transform === 'rotate(10deg)' && s.box.style.left === '70px' && s.box.style.width === '240px');
    // Typing through beforeinput, a style, an alignment.
    s.setSel(3, 3);
    s.root.dispatchEvent(new InputEvent('beforeinput', { inputType: 'insertText', data: 'Z', cancelable: true, bubbles: true }));
    s.setSel(0, 2);
    await s.applyStyle('bold', true);
    s.align('right');
    s.root.dispatchEvent(new InputEvent('beforeinput', { inputType: 'deleteContentBackward', cancelable: true, bubbles: true }));
    check('text edit: typing, deleting and styling go through the model', M.modelText(s.paras).startsWith(' Zverano') && s.paras[0].align === 'right', M.modelText(s.paras));
    s.undo();
    check('text edit: Ctrl+Z while editing undoes inside the session', M.modelText(s.paras).startsWith('Un Zverano') && s.paras[0].runs[0].bold === true, M.modelText(s.paras));
    s.redo();
    const store = new DocStore({ project, docs: new Map([['s01', { spread: { elements: [el] } }]]) });
    const prev = store.elements('s01').slice();
    s.end('escape');
    s.end('outside');
    document.dispatchEvent(new PointerEvent('pointerdown', { bubbles: true }));
    check('text edit: editing ends once (Esc, then a click outside)', calls === 1 && !isEditingText(el) && !s.box.isConnected && !s.bar.isConnected);
    check('text edit: the untouched paragraphs of the result are the original objects', result[1] === el.text[1] && result[2] === el.text[2] && result[0].align === 'right');
    store.putLive('s01', { ...el, text: result });
    const hist = new History({ store });
    const cmd = diffChange('s01', 'Edit text', prev, store.elements('s01').slice(), { selBefore: ['e9'], selAfter: ['e9'] });
    hist.push(cmd);
    check('text edit: one editing session is one undo step', hist.undoStack.length === 1 && hist.undoLabel === 'Edit text');
    // Nothing edited: the same paragraphs come back (no save).
    let same = null;
    const s2 = new TextEditSession(ed, el, { onDone: (p) => { same = p; } });
    s2.end('escape');
    check('text edit: a session without changes gives back the same paragraphs', same === el.text);
    scroller.remove();
  }
}
