// The scope picker: "Choose what you are looking at". Opens from the sidebar scope button and Cmd/Ctrl+O.
// Tabs: Projects, Folders (a tree read lazily from `structure`, one level per folder opened), Recent (folders chosen in this browser).
// "Use this scope" is a real link to the screen with the folder in the URL (`focus`), so Back and Forward undo it.
import { h, cx, mount } from '../../core/h.js';
import { icon } from '../../core/icons.js';
import { number, relativeTime, exactTime } from '../../core/format.js';
import { trapFocus, rememberFocus, announce } from '../../core/a11y.js';
import { ask, dataOf, isAbort, ToolNotRegisteredError } from '../../core/api.js';
import { Button, Checkbox, Segmented, Kind, NotAvailable, ErrorState, Skeleton } from '../../components/index.js';
import { parseStructure, childrenOf, sortFolders, languageBadge } from '../folders/parse.js';
import { normalizePath, parentOf, baseName, pathChain, scopeHashFor, recentScopes, rememberScope, scopeLabel } from './scope.js';

const PAGE = 200;
const SEARCH_LIMIT = 1000;
const SHOW_STEP = 50;

/**
 * @param {{project: string, focus: string, flags: {subfolders: boolean, repos: boolean}, hasStructure: boolean,
 *   route: string, keep?: object, onClose: () => void, go: (hash: string) => void}} props
 *   route: where "Use this scope" goes (the current screen when it takes a folder, otherwise Folders and modules).
 *   keep: other query entries to carry to that screen.
 *   onUse: called after "Use this scope" has started the navigation (the overlay puts focus back on the screen).
 * @returns {{el: HTMLElement, close: () => void, focus: () => void}}
 */
export function ScopePicker({ project, focus, flags, hasStructure, route, keep = {}, onClose, onUse }) {
  const restore = rememberFocus();
  const ctl = new AbortController();
  let closed = false;
  let tab = 'folders';
  let query = '';
  let pending = normalizePath(focus);
  const pendingFlags = { subfolders: flags.subfolders !== false, repos: !!flags.repos };
  let na = !hasStructure;
  /** @type {Map<string, any>} */ const groups = new Map();
  const expanded = new Set(['', ...pathChain(pending).slice(0, -1)]);
  let everything = null; // the flat list used by search: { status, folders, truncated }
  let showMax = SHOW_STEP; // how many search matches are drawn; "Show more" adds SHOW_STEP
  let seq = 0;

  // ---- data ----------------------------------------------------------------------------------------------
  function request(path) {
    const token = ++seq;
    groups.set(path, { status: 'loading', token });
    ask('structure', { path, depth: 1, include_subfolders: true, limit: PAGE }, { signal: ctl.signal, strict: true }).then((a) => {
      if (closed || groups.get(path).token !== token) return;
      const s = parseStructure(dataOf(a));
      groups.set(path, { status: 'ok', folders: s.folders, truncated: s.truncated, token });
    }).catch((err) => {
      if (closed || isAbort(err)) return;
      if (err instanceof ToolNotRegisteredError) { na = true; return; }
      groups.set(path, { status: 'error', error: err, token });
    }).finally(() => { if (!closed) paint(); });
  }
  function loadEverything() {
    if (everything) return;
    everything = { status: 'loading' };
    ask('structure', { path: '', depth: 8, include_subfolders: true, limit: SEARCH_LIMIT }, { signal: ctl.signal, strict: true }).then((a) => {
      const s = parseStructure(dataOf(a));
      everything = { status: 'ok', folders: s.folders, truncated: s.truncated };
    }).catch((err) => {
      if (closed || isAbort(err)) return;
      if (err instanceof ToolNotRegisteredError) na = true;
      everything = { status: 'error', error: err };
    }).finally(() => { if (!closed) paint(); });
  }
  function ensure() {
    if (na) return;
    for (const p of expanded) if (!groups.has(p)) request(p);
  }

  // ---- shell of the dialog -------------------------------------------------------------------------------
  const search = h('input', {
    class: 'nv-search', type: 'text', placeholder: 'Find a project, folder or module', autocomplete: 'off', spellcheck: 'false',
    aria: { label: 'Find a project, folder or module' },
  });
  const searchBox = h('div', { class: 'inp nv-inp' }, icon('search', { size: 's' }), search);
  const seg = Segmented({
    items: [{ id: 'projects', label: 'Projects' }, { id: 'folders', label: 'Folders' }, { id: 'recent', label: 'Recent' }], selected: tab, label: 'What to choose from',
    onSelect: (id) => { tab = id; paint(); },
  });
  seg.classList.add('fit');
  const body = h('div', { class: 'nv-body' });
  const subs = Checkbox({ label: 'Include subfolders', checked: pendingFlags.subfolders, onChange: (v) => { pendingFlags.subfolders = v; paintUse(); } });
  const repos = Checkbox({ label: 'Include other repositories', checked: pendingFlags.repos, onChange: (v) => { pendingFlags.repos = v; paintUse(); } });
  const use = Button({ label: 'Use this scope', variant: 'primary', href: '#/', onClick: () => { rememberScope(pending); setTimeout(() => { close(false); if (onUse) onUse(); }, 0); } });
  const cancel = Button({ label: 'Cancel', onClick: () => close(true) });
  const dialog = h('section', { class: 'card c nv-dialog', role: 'dialog', aria: { modal: true, label: 'Scope picker' } },
    h('div', { class: 'card-h' }, h('h2', { class: 'h2' }, 'Choose what you are looking at'), h('span', { class: 'kbd', aria: { hidden: true } }, '⌘ O')),
    h('div', { class: 'pad c g12 nv-top' }, searchBox, seg),
    body,
    h('div', { class: 'nv-foot' }, h('div', { class: 'c g8' }, subs, repos), h('div', { class: 'r g8' }, cancel, use)));
  const el = h('div', { class: 'nv-wrap' }, h('div', { class: 'scrim', on: { click: () => close(true) } }), dialog);

  function paintUse() { use.setAttribute('href', scopeHashFor(route, pending, keep, pendingFlags)); }

  // ---- rows ----------------------------------------------------------------------------------------------
  const check = () => icon('check', { size: 's', class: 'nv-check' });

  function choose(path) { pending = normalizePath(path); paint(); }
  function useNow() { use.click(); }

  function projectRow() {
    const on = pending === '';
    return h('div', { class: cx('row-i tight nv-row', { on }), role: 'option', tabindex: -1, aria: { selected: on }, data: { path: '' }, on: { click: () => choose(''), dblclick: useNow } },
      h('span', { class: cx('ico-b sm24', { acc: on }) }, icon('folder', { size: 's' })), h('b', { class: 'f1 ell' }, project), h('span', { class: 'chip line' }, 'Whole project'), on ? check() : null);
  }

  function treeRows() {
    const rows = [];
    const walk = (parent, level) => {
      const g = groups.get(parent);
      if (!g) return;
      if (g.status === 'loading') { rows.push({ ph: 'loading', level, parent }); return; }
      if (g.status === 'error') { rows.push({ ph: 'error', level, parent }); return; }
      for (const f of sortFolders(childrenOf(g.folders, parent), 'name')) {
        const open = expanded.has(f.path);
        const child = groups.get(f.path);
        const leaf = !!child && child.status === 'ok' && childrenOf(child.folders, f.path).length === 0;
        rows.push({ f, level, open: open && !leaf, leaf });
        if (open && !leaf) walk(f.path, level + 1);
      }
    };
    walk('', 0);
    return rows;
  }

  function treeItem(r) {
    if (r.ph) {
      return h('div', { class: 'trow nv-row nv-ph', role: 'treeitem', tabindex: -1, aria: { level: r.level + 1, busy: r.ph === 'loading' ? true : undefined }, data: { ph: r.ph, parent: r.parent } },
        h('span', { class: 'fo-ind', style: { '--lvl': r.level } }), h('span', { class: 'fo-caret leaf' }, icon('chevronRight', { size: 's' })),
        r.ph === 'loading' ? [Skeleton({ width: '40%' }), h('span', { class: 'sr-only' }, 'Loading folders')] : h('span', { class: 'f1 ell crit-ink' }, 'Could not load folders. Press Enter to try again.'));
    }
    const f = r.f;
    const on = f.path === pending;
    const badge = languageBadge(f.language);
    return h('div', { class: cx('trow nv-row', { on }), role: 'treeitem', tabindex: -1, title: f.path, data: { path: f.path }, aria: { level: r.level + 1, expanded: r.leaf ? undefined : r.open, selected: on } },
      h('span', { class: 'fo-ind', style: { '--lvl': r.level } }),
      h('span', { class: cx('fo-caret', { leaf: r.leaf }), data: { caret: 'true' } }, icon(r.open ? 'chevronDown' : 'chevronRight', { size: 's' })),
      f.kind === 'module' ? Kind({ kind: badge || 'M', label: badge || 'M' }) : icon('folder', { class: 'fo-folder' }),
      h('span', { class: cx('f1 ell', r.level === 0 ? '' : 'mono', { b: on }) }, f.name, h('span', { class: 'sr-only' }, f.kind === 'module' ? ' module' : ' folder')),
      f.files !== null ? h('span', { class: 'sub sm nw' }, number(f.files) + (f.files === 1 ? ' file' : ' files')) : null,
      on ? check() : null);
  }

  function searchRows() {
    const q = query.trim().toLowerCase();
    if (!everything || everything.status === 'loading') return h('div', { class: 'pad' }, Skeleton({ width: '70%' }));
    if (everything.status === 'error') return h('div', { class: 'pad' }, ErrorState({ error: everything.error, onRetry: () => { everything = null; loadEverything(); paint(); } }));
    const all = everything.folders.filter((f) => f.path.toLowerCase().includes(q))
      .sort((a, b) => Number(b.name.toLowerCase().startsWith(q)) - Number(a.name.toLowerCase().startsWith(q)) || a.path.length - b.path.length || a.path.localeCompare(b.path));
    const hits = all.slice(0, showMax);
    if (!hits.length) return h('p', { class: 'sub nv-note' }, 'No folder or module matches “' + query.trim() + '”. Try fewer letters.');
    const more = all.length - hits.length;
    // a cut list always says so: "Showing 50 of 312 matches", with the next page one click away
    return [
      h('span', { class: 'lbl nv-lbl', role: 'status' }, more > 0 ? 'Showing ' + number(hits.length) + ' of ' + number(all.length) + ' matches' : hits.length + (hits.length === 1 ? ' match' : ' matches')),
      h('div', { class: 'nv-list', role: 'listbox', aria: { label: 'Matching folders' } }, hits.map((f) => h('div', {
        class: cx('trow nv-row', { on: f.path === pending }), role: 'option', tabindex: -1, title: f.path, data: { path: f.path }, aria: { selected: f.path === pending },
      }, f.kind === 'module' ? Kind({ kind: languageBadge(f.language) || 'M' }) : icon('folder', { class: 'fo-folder' }),
      h('span', { class: 'mono f1 ell' }, f.path), f.path === pending ? check() : null))),
      more > 0 ? h('div', { class: 'nv-note' }, Button({ label: 'Show ' + number(Math.min(SHOW_STEP, more)) + ' more', size: 'sm', onClick: () => {
        const at = showMax;
        showMax += SHOW_STEP;
        paint();
        const next = body.querySelectorAll('[role="option"][data-path]')[at];
        if (next) next.focus();
      } })) : null,
      everything.truncated ? h('p', { class: 'sub sm nv-note' }, 'Search covers the first ' + number(everything.folders.length) + ' folders the server returned.') : null,
    ];
  }

  function paintFolders() {
    if (na) return h('div', { class: 'pad' }, NotAvailable({ feature: 'Folders', enabledBy: 'Turns on when the server registers the structure tool.', center: true }));
    if (query.trim()) { loadEverything(); return searchRows(); }
    const top = groups.get('');
    if (top && top.status === 'error') return h('div', { class: 'pad' }, ErrorState({ error: top.error, onRetry: () => { request(''); paint(); } }));
    if (top && top.status === 'ok' && !top.folders.length) return h('p', { class: 'sub nv-note' }, 'The index has no folders yet.');
    const rows = treeRows();
    const tree = h('div', { class: 'nv-tree', role: 'tree', aria: { label: 'Folders in ' + project } }, rows.length ? rows.map(treeItem) : h('div', { class: 'pad' }, Skeleton({ width: '60%' })));
    return [
      h('span', { class: 'lbl nv-lbl' }, 'Project'),
      h('div', { class: 'nv-list', role: 'listbox', aria: { label: 'Project' } }, projectRow()),
      h('span', { class: 'lbl nv-lbl' }, 'Folders in ' + project), tree];
  }

  function paintProjects() {
    const q = query.trim().toLowerCase();
    const show = !q || project.toLowerCase().includes(q);
    return [
      h('span', { class: 'lbl nv-lbl' }, 'Project'),
      show ? h('div', { class: 'nv-list', role: 'listbox', aria: { label: 'Projects' } }, projectRow()) : h('p', { class: 'sub nv-note' }, 'No project matches “' + query.trim() + '”.'),
      h('p', { class: 'sub sm nv-note' }, 'Switching to another project is not available on this server yet.'),
    ];
  }

  function paintRecent() {
    const q = query.trim().toLowerCase();
    const list = recentScopes().filter((r) => !q || (r.path || project).toLowerCase().includes(q));
    if (!list.length) {
      return h('p', { class: 'sub nv-note' }, q ? 'No recent scope matches “' + query.trim() + '”.' : 'Scopes you choose will be listed here. They are kept in this browser only.');
    }
    return [
      h('span', { class: 'lbl nv-lbl' }, 'Recent in this browser'),
      h('div', { class: 'nv-list', role: 'listbox', aria: { label: 'Recent scopes' } }, list.map((r) => h('div', {
        class: cx('row-i tight nv-row', { on: r.path === pending }), role: 'option', tabindex: -1, data: { path: r.path }, aria: { selected: r.path === pending },
      }, icon('folder', { class: 'fo-folder' }), h('span', { class: cx('f1 ell', { mono: !!r.path }) }, scopeLabel(project, r.path)),
      h('span', { class: 'sub sm nw', title: exactTime(r.at) }, relativeTime(r.at)), r.path === pending ? check() : null))),
    ];
  }

  function paint() {
    if (closed) return;
    const had = body.contains(document.activeElement) ? document.activeElement : null;
    const kept = had && had.dataset ? { path: had.dataset.path, ph: had.dataset.ph, parent: had.dataset.parent } : null;
    seg.setSelected(tab);
    mount(body, tab === 'projects' ? paintProjects() : tab === 'recent' ? paintRecent() : paintFolders());
    paintUse();
    ensure();
    // one tab stop in the list: the chosen row, or the first
    const items = [...body.querySelectorAll('[role="treeitem"], [role="option"]')];
    const stop = items.find((i) => i.getAttribute('aria-selected') === 'true') || items[0];
    if (stop) stop.tabIndex = 0;
    if (kept) {
      const again = items.find((i) => (kept.ph ? i.dataset.ph === kept.ph && i.dataset.parent === kept.parent : i.dataset.path === kept.path));
      if (again) again.focus({ preventScroll: true });
    }
  }

  // ---- interaction -----------------------------------------------------------------------------------------
  function toggle(path, open) {
    const want = open === undefined ? !expanded.has(path) : open;
    if (want) { expanded.add(path); if (!groups.has(path)) request(path); } else expanded.delete(path);
    paint();
  }
  body.addEventListener('click', (e) => {
    const row = e.target.closest('[role="treeitem"], [role="option"]');
    if (!row || !body.contains(row)) return;
    if (row.dataset.ph === 'error') { request(row.dataset.parent); paint(); return; }
    if (row.dataset.ph) return;
    if (row.dataset.path === undefined) return;
    if (e.target.closest('[data-caret]')) { toggle(row.dataset.path); return; }
    choose(row.dataset.path);
    const again = body.querySelector('[data-path="' + CSS.escape(row.dataset.path) + '"]');
    if (again) again.focus({ preventScroll: true });
  });
  body.addEventListener('dblclick', (e) => { const row = e.target.closest('[role="treeitem"], [role="option"]'); if (row && row.dataset.path !== undefined) { choose(row.dataset.path); useNow(); } });
  body.addEventListener('keydown', (e) => {
    const row = e.target.closest && e.target.closest('[role="treeitem"], [role="option"]');
    if (!row || e.altKey || e.ctrlKey || e.metaKey) return;
    const list = [...body.querySelectorAll('[role="treeitem"], [role="option"]')];
    const i = list.indexOf(row);
    const go = (t) => { if (t) { e.preventDefault(); t.focus(); } };
    const level = Number(row.getAttribute('aria-level') || 0);
    for (const r of list) r.tabIndex = r === row ? 0 : -1;
    switch (e.key) {
      case 'ArrowDown': go(list[i + 1]); break;
      case 'ArrowUp': go(list[i - 1]); break;
      case 'Home': go(list[0]); break;
      case 'End': go(list[list.length - 1]); break;
      case 'ArrowRight': {
        const ex = row.getAttribute('aria-expanded');
        if (ex === 'false') { e.preventDefault(); toggle(row.dataset.path, true); } else if (ex === 'true' && list[i + 1] && Number(list[i + 1].getAttribute('aria-level')) === level + 1) go(list[i + 1]);
        break;
      }
      case 'ArrowLeft': {
        if (row.getAttribute('aria-expanded') === 'true') { e.preventDefault(); toggle(row.dataset.path, false); break; }
        for (let j = i - 1; j >= 0; j--) if (Number(list[j].getAttribute('aria-level')) === level - 1) { go(list[j]); break; }
        break;
      }
      case ' ': e.preventDefault(); if (row.dataset.path !== undefined) choose(row.dataset.path); break;
      case 'Enter':
        e.preventDefault();
        if (row.dataset.ph === 'error') { request(row.dataset.parent); paint(); } else if (row.dataset.path !== undefined) { choose(row.dataset.path); useNow(); }
        break;
      default:
    }
  });
  body.addEventListener('focusin', (e) => {
    const row = e.target.closest && e.target.closest('[role="treeitem"], [role="option"]');
    if (row) for (const r of body.querySelectorAll('[role="treeitem"], [role="option"]')) r.tabIndex = r === row ? 0 : -1;
  });

  search.addEventListener('input', () => { query = search.value; showMax = SHOW_STEP; paint(); });
  search.addEventListener('keydown', (e) => {
    if (e.key === 'ArrowDown') {
      const first = body.querySelector('[role="treeitem"], [role="option"]');
      if (first) { e.preventDefault(); (body.querySelector('[tabindex="0"]') || first).focus(); }
    } else if (e.key === 'Enter') {
      e.preventDefault();
      const first = body.querySelector('[role="option"][data-path], [role="treeitem"][data-path]');
      if (first) { choose(first.dataset.path); useNow(); }
    }
  });
  el.addEventListener('keydown', (e) => { if (e.key === 'Escape') { e.preventDefault(); e.stopPropagation(); close(true); } });
  const untrap = trapFocus(dialog);

  function close(refocus) {
    if (closed) return;
    closed = true;
    ctl.abort();
    untrap();
    if (el.parentNode) el.parentNode.removeChild(el);
    onClose();
    if (refocus) restore();
  }

  paint();
  announce('Scope picker open');
  return { el, close: () => close(true), focus: () => search.focus() };
}
