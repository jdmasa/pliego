// Server-sent events (editor.md §6.4): hello, file-changed, media-changed, lock, lock-request, lock-lost.
// EventSource reconnects by itself; the Editor re-checks revs after every hello. In mock mode the stream
// comes from web/dev/mock-edit.js (openMockEvents).

import { isMock, encPid } from '../api.js';
import { getLang } from '../i18n.js';

const TYPES = ['hello', 'file-changed', 'media-changed', 'lock', 'lock-request', 'lock-lost', 'book-deleted'];

/**
 * Open the event stream of a book.
 * @param {string} pid
 * @param {string|null} session
 * @param {(type:string, data:any)=>void} onEvent
 * @returns {{close:()=>void}}
 */
export function openEvents(pid, session, onEvent) {
  let src = null;
  let closed = false;
  const attach = (s) => {
    if (closed) { s.close(); return; }
    src = s;
    for (const t of TYPES) {
      s.addEventListener(t, (ev) => {
        let data = null;
        try { data = ev.data ? JSON.parse(ev.data) : null; } catch { data = null; }
        if (t === 'book-deleted') { closed = true; clearTimeout(timer); s.close(); }
        try { onEvent(t, data); } catch (e) { console.error('Event handler failed', t, e); }
      });
    }
    s.addEventListener('error', () => {
      onEvent('stream-error', null);
      // EventSource gives up for good on an HTTP error (401 after Pliego was started again, 404/410):
      // open a new stream a little later, so the window comes back by itself (review UX-2).
      if (!closed && !isMock && s.readyState === 2 && s === src) {
        clearTimeout(timer);
        timer = setTimeout(open, Math.min(30000, 2000 * 2 ** Math.min(tries++, 4)));
      }
    });
    s.addEventListener('hello', () => { tries = 0; });
  };
  const q = `pid=${encPid(pid)}${session ? `&session=${encodeURIComponent(session)}` : ''}&lang=${encodeURIComponent(getLang())}`;
  let timer = 0, tries = 0;
  const open = () => {
    if (closed) return;
    if (typeof EventSource !== 'undefined') attach(new EventSource(`/api/events?${q}`, { withCredentials: true }));
  };
  if (isMock) {
    import('../../dev/mock-edit.js').then((m) => attach(m.openMockEvents(pid, session)));
  } else {
    open();
  }
  return { close() { closed = true; clearTimeout(timer); if (src) src.close(); } };
}
