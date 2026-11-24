import { h, cx, mount } from '../core/h.js';
import { icon as makeIcon } from '../core/icons.js';
import { uid, announce, rememberFocus } from '../core/a11y.js';
import { Segmented } from './segmented.js';
import { Kind } from './kind.js';
import { ConfidenceBadge } from './confidence-badge.js';
import { Stat } from './card.js';

/** The filter chips of the mock. */
export const PALETTE_FILTERS = [
  { id: 'all', label: 'All' }, { id: 'symbols', label: 'Symbols' }, { id: 'files', label: 'Files' },
  { id: 'routes', label: 'Routes' }, { id: 'tables', label: 'Tables' }, { id: 'commands', label: 'Commands' },
  { id: 'text', label: 'Text in code' },
];

/**
 * @typedef {object} PaletteItem
 * @property {string} id unique within the result set
 * @property {string} title main text (mono for code kinds)
 * @property {string} [sub] second line (file:line, route owner ...)
 * @property {string} [kind] a Kind badge (fn, rt, T, db, ev, Go, TS ...)
 * @property {string} [icon] an icon name drawn in a small box (used for commands instead of kind)
 * @property {boolean} [mono] force mono for title/sub (default: true when `kind` is set)
 * @property {object} [preview] { title, text, stats: [{value, label, tone}], evidenceLabel, evidence: [{name, grade}], actions: [{label, keys}] }
 * @property {any} [data] anything the caller wants back in onSelect
 */
/** @typedef {{id: string, label: string, items: PaletteItem[]}} PaletteGroup */

const MODES = (e) => (e.metaKey || e.ctrlKey ? 'graph' : e.altKey ? 'impact' : 'open');

function previewNode(item, renderPreview) {
  if (renderPreview) { const custom = renderPreview(item); if (custom) return custom; }
  const p = item && item.preview;
  const label = h('span', { class: 'lbl' }, 'Preview'); // the mock's pane heading; a custom renderPreview draws its own
  if (!item) return h('div', { class: 'c g12' }, label, h('p', { class: 'sub' }, 'Select a result to preview it.'));
  if (!p) {
    return h('div', { class: 'c g12' }, label, h('div', { class: 'c g4' }, h('span', { class: 'pal-pt' }, item.title), item.sub ? h('span', { class: 'sub' }, item.sub) : null));
  }
  return h('div', { class: 'c g12' }, label,
    h('div', { class: 'c g4' }, h('span', { class: 'pal-pt' }, p.title || item.title), p.text ? h('span', { class: 'sub' }, p.text) : null),
    p.stats && p.stats.length ? h('div', { class: 'card pal-stats' }, p.stats.map((s) => Stat(s))) : null,
    p.evidence && p.evidence.length ? h('div', { class: 'pal-ev' }, h('span', { class: 'lbl' }, p.evidenceLabel || 'Strongest evidence'),
      p.evidence.map((r) => h('div', { class: 'pal-line' }, h('span', { class: 'mono' }, r.name), ConfidenceBadge({ grade: r.grade })))) : null,
    p.actions && p.actions.length ? h('div', { class: 'pal-acts' }, p.actions.map((a) => h('div', { class: 'pal-line' }, h('span', { class: 'ink2' }, a.label), h('span', { class: 'kbd' }, a.keys)))) : null);
}

/**
 * The search and commands overlay (UI only). Mount the returned `el` on document.body; the caller supplies the data.
 * @param {{
 *   getResults: (q: {query: string, filter: string, signal: AbortSignal}) => Promise<PaletteGroup[] | {groups: PaletteGroup[], note?: {title: string, text?: string}}>,
 *   onSelect: (item: PaletteItem, mode: 'open'|'graph'|'impact') => void,
 *   onClose: () => void,
 *   filters?: {id: string, label: string}[], initialQuery?: string, initialFilter?: string, placeholder?: string,
 *   renderPreview?: (item: PaletteItem) => Node|null, footerLeft?: Node, debounce?: number
 * }} props
 *   getResults is called on open (empty query) and after each pause in typing (`debounce`, 100 ms), with an AbortSignal that
 *   fires when a newer query starts, so a stale request is cancelled. Return groups in display order. Throw to show "Search is
 *   not available right now". Return { groups: [], note } to explain an empty result ("Nothing matched ...", "Did you mean ...").
 *   Return { groups, note?, pending: true } for an answer that is not final yet (the list stays marked busy), and call
 *   `onLate({ force })` (passed in) when more of it has arrived: the overlay asks again, keeping the person's place unless
 *   `force`. Opens with focus in the input and restores focus to the previous element on close.
 *   Enter never acts on a stale list: while the results on screen are not those of what is typed and the chosen filter (or
 *   are pending), the list is aria-busy and Enter is held, then carried out on the fresh list as soon as it is painted.
 *   Keys: Up/Down move, Enter opens, Cmd/Ctrl+Enter = 'graph', Alt+Enter = 'impact', Tab/Shift+Tab cycle the filter, '/' (empty input)
 *   jumps to Commands, Esc closes. Results are role="option" in a listbox; the input is a combobox (aria-activedescendant).
 * @returns {{el: HTMLElement, close: () => void, focus: () => void}}
 */
export function Palette({ getResults, onSelect, onClose, filters = PALETTE_FILTERS, initialQuery = '', initialFilter = 'all', placeholder = 'Search or run a command', renderPreview, footerLeft, debounce = 100 } = {}) {
  const listId = uid('pal-list');
  const optId = (i) => `${listId}-opt-${i}`;
  const restore = rememberFocus();
  let query = initialQuery;
  let filter = initialFilter;
  let groups = [];
  let flat = [];
  let active = 0;
  let controller = null;
  let timer = null;
  let note = null;
  let failed = false;
  let closed = false;
  let painted = null; // query and filter of the results on screen
  let pending = false; // the results on screen are not final yet
  let held = null; // an Enter pressed on a stale list: its mode, carried out once the fresh list is painted
  const keyOf = (q, f) => f + '\u0000' + String(q || '').trim();
  const stale = () => pending || painted !== keyOf(query, filter);

  const input = h('input', {
    class: 'pal-input', type: 'text', role: 'combobox', value: initialQuery, placeholder, autocomplete: 'off', spellcheck: 'false',
    aria: { label: 'Search or run a command', expanded: true, controls: listId, autocomplete: 'list', haspopup: 'listbox' },
  });
  const list = h('div', { class: 'pal-list', id: listId, role: 'listbox', aria: { label: 'Results' } });
  const prev = h('div', { class: 'pal-prev', aria: { label: 'Preview' } });
  const seg = Segmented({ items: filters, selected: filter, label: 'Filter results', onSelect: (id) => { filter = id; markBusy(); run(true); input.focus(); } });
  // Tab cycles the filter, so the chips themselves are not extra tab stops
  seg.querySelectorAll('button').forEach((b) => b.setAttribute('tabindex', '-1'));

  const dialog = h('div', { class: 'card pal', role: 'dialog', aria: { modal: true, label: 'Search and commands' } },
    h('div', { class: 'pal-head' }, makeIcon('search', { size: 'l' }), input, h('span', { class: 'kbd' }, 'Esc')),
    h('div', { class: 'pal-filters' }, seg),
    h('div', { class: 'pal-body' }, list, prev),
    h('div', { class: 'pal-foot' },
      footerLeft || h('span', null),
      h('span', { class: 'pal-keys' }, h('span', { class: 'kbd', aria: { label: 'Up arrow' } }, '↑'), h('span', { class: 'kbd', aria: { label: 'Down arrow' } }, '↓'), 'move',
        h('span', { class: 'kbd' }, 'Tab'), 'filter', h('span', { class: 'kbd' }, '/'), 'commands')));
  const el = h('div', { class: 'pal-wrap' }, h('div', { class: 'scrim', on: { click: () => close() } }), dialog);

  function paintActive() {
    const opts = list.querySelectorAll('[role="option"]');
    opts.forEach((o, i) => {
      const on = i === active;
      o.classList.toggle('active', on);
      o.setAttribute('aria-selected', String(on));
    });
    if (opts[active]) { input.setAttribute('aria-activedescendant', opts[active].id); if (active === 0) list.scrollTop = 0; else opts[active].scrollIntoView({ block: 'nearest' }); } // the first result shows its group label too else input.removeAttribute('aria-activedescendant');
    mount(prev, previewNode(flat[active], renderPreview));
  }

  function paint() {
    flat = groups.flatMap((g) => g.items);
    active = Math.min(active, Math.max(0, flat.length - 1));
    let i = 0;
    const body = groups.map((g) => h('div', { class: 'pal-group', role: 'group', aria: { label: g.label } },
      h('span', { class: 'lbl pal-lbl', aria: { hidden: true } }, g.label),
      g.items.map((it) => {
        const idx = i++;
        const mono = it.mono ?? !!it.kind;
        return h('div', { class: 'pal-item', role: 'option', id: optId(idx), aria: { selected: false }, data: { id: it.id },
          on: { click: (e) => choose(it, MODES(e)), mousemove: () => { if (active !== idx) { active = idx; paintActive(); } } } },
          it.kind ? Kind({ kind: it.kind }) : it.icon ? h('span', { class: 'ico-b sm24' }, makeIcon(it.icon, { size: 's' })) : null,
          h('span', { class: 'pal-main' }, h('span', { class: cx('pal-t', { m: mono && it.kind }) }, it.title), it.sub ? h('span', { class: cx('pal-s', { m: mono }) }, it.sub) : null),
          idx === active ? h('span', { class: 'kbd' }, '↵') : null);
      })));
    const empty = !flat.length ? h('div', { class: 'pal-note' },
      h('span', { class: 'b' }, failed ? 'Search is not available right now' : note ? note.title : query ? 'Nothing matched “' + query + '”' : 'Nothing to show yet'),
      !failed && note && note.text ? h('span', { class: 'sub sm' }, note.text) : null) : null;
    mount(list, body, empty);
    paintActive();
  }

  function markBusy() {
    if (stale()) list.setAttribute('aria-busy', 'true'); else list.removeAttribute('aria-busy');
  }

  async function run(immediate, keepPlace = false) {
    clearTimeout(timer);
    const go = async () => {
      if (controller) controller.abort();
      controller = new AbortController();
      const mine = controller;
      const key = keyOf(query, filter);
      const onLate = (o) => {
        if (mine.signal.aborted || closed) return;
        const force = !!(o && o.force);
        if (!force && active !== 0) return; // the person has moved off the first result: keep their place
        run(true, !force);
      };
      let isPending = false;
      try {
        const res = await getResults({ query, filter, signal: mine.signal, onLate });
        if (mine.signal.aborted || closed) return;
        groups = (Array.isArray(res) ? res : res && res.groups) || [];
        note = Array.isArray(res) || !res ? null : res.note || null;
        isPending = !Array.isArray(res) && !!(res && res.pending);
        failed = false;
      } catch (err) {
        if (mine.signal.aborted || closed || (err && err.name === 'AbortError')) return;
        groups = []; note = null; failed = true;
      }
      if (!keepPlace) active = 0;
      painted = key;
      pending = isPending;
      paint();
      markBusy();
      const n = groups.reduce((a, g) => a + g.items.length, 0);
      announce(n === 1 ? '1 result' : n + ' results');
      if (held && !stale()) { const mode = held; held = null; if (!failed) choose(flat[active], mode); }
    };
    if (immediate) await go(); else timer = setTimeout(go, debounce);
  }

  function choose(item, mode) { if (!item) return; onSelect(item, mode); close(); }
  function close() {
    if (closed) return;
    closed = true;
    clearTimeout(timer);
    if (controller) controller.abort();
    if (el.parentNode) el.parentNode.removeChild(el);
    onClose();
    restore();
  }

  input.addEventListener('input', () => {
    if (input.value === '/' && !query) { input.value = ''; filter = 'commands'; seg.setSelected('commands'); query = ''; run(true); return; }
    query = input.value;
    markBusy();
    run(false);
  });
  el.addEventListener('keydown', (e) => {
    if (e.key === 'Escape') { e.preventDefault(); close(); return; }
    if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
      e.preventDefault();
      if (!flat.length) return;
      active = (active + (e.key === 'ArrowDown' ? 1 : -1) + flat.length) % flat.length;
      paintActive();
    } else if (e.key === 'Enter') {
      e.preventDefault();
      // the list on screen is for something else: hold Enter until the fresh list is painted
      if (stale()) { held = MODES(e); markBusy(); return; }
      choose(flat[active], MODES(e));
    } else if (e.key === 'Tab') {
      e.preventDefault();
      const i = filters.findIndex((f) => f.id === filter);
      const next = filters[(i + (e.shiftKey ? -1 : 1) + filters.length) % filters.length];
      filter = next.id;
      seg.setSelected(filter);
      markBusy();
      run(true);
    }
  });
  paint();
  run(true);
  return { el, close, focus: () => input.focus() };
}
