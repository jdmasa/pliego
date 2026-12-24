// Catalan dictionary (docs/i18n.md): English text → Catalan, split by area so they can be edited apart.
// Each ca-*.js file is `export default { ...strict JSON... };` so the Go check can read it.
// Messages written by the server are translated by the server (internal/i18n), not here.
import ui from './ca-ui.js';
import editor from './ca-editor.js';
import exp from './ca-export.js';

export default { ...ui, ...editor, ...exp };
