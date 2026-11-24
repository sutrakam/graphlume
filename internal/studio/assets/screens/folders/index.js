// Folders and modules: #/folders?focus=<folder>&sel=<folder>&view=map&sort=<id>&subfolders=0&repos=1
// Reads the `structure` tool one level at a time (depth 1 per folder that is opened). Every figure on screen is that answer.
// The URL carries the scope (focus), the selected folder (sel), the view and the sort, so Back and Forward reproduce a view exactly.
import { h, mount } from '../../core/h.js';
import { loadCss } from '../../core/css.js';
import { icon } from '../../core/icons.js';
import { isAbort, dataOf, ToolNotRegisteredError } from '../../core/api.js';
import { parseHash } from '../../core/router.js';
import { Page, PageHead, Card, Button, Segmented, EmptyState, NotAvailable, ErrorState, Banner } from '../../components/index.js';
import { ScopeBar } from '../../components/scopebar.js';
import { Skeleton } from '../../components/skeleton.js';
import { focusOf, scopeFlags, scopeHash, scopeCrumbs, normalizePath, parentOf, baseName, pathChain } from '../navigation/scope.js';
import { projectName, DEFAULT_NAME } from '../navigation/project.js';
import { installNavigation, syncRailScope } from '../navigation/overlays.js';
import {
  parseStructure, childrenOf, sortFolders, visibleRows, findFolder, mergeEdges, SORTS, DEFAULT_SORT, sortLabel, validSort,
} from './parse.js';
import { Tree, mountTree } from './tree.js';
import { Inspector, ReposNote } from './inspector.js';
import { SizeMap } from './map.js';
import { openMenu } from './menu.js';

export const title = 'Folders & modules';

const PAGE = 200;
const TREE_LABEL = 'Folders and modules';

function SkeletonRows({ count = 6 } = {}) {
  return h('div', { class: 'fo-skel', role: 'status', aria: { busy: true } }, h('span', { class: 'sr-only' }, 'Loading folders'),
    Array.from({ length: count }, (_, i) => h('div', { class: 'fo-skel-row' }, Skeleton({ width: (70 - (i % 3) * 14) + '%' }))));
}

/** @param {import('../../app.js').ScreenContext | any} ctx0 */
export default async function folders(ctx0) {
  await loadCss(new URL('./folders.css', import.meta.url));
  installNavigation();

  let ctx = ctx0;
  let alive = true;
  let unavailable = !ctx.hasTool('structure');
  let project = DEFAULT_NAME;
  let seq = 0;
  /** @type {Map<string, {status: 'loading'|'ok'|'error', folders?: any[], truncated?: boolean, error?: Error, token: number, signal?: AbortSignal}>} */
  const groups = new Map();
  const answersEdges = new Map();
  const expanded = new Set();
  let edgesKnown = false;
  let skeletonOn = false;
  let skeletonTimer = null;
  let lastFlagsKey = null;
  let lastFocus = null;
  let scheduled = false;
  let sortMenu = null;
  let siblingMenu = null;

  // ---- URL state --------------------------------------------------------------------------------------
  const read = () => {
    const q = ctx.query;
    const sel = normalizePath(Array.isArray(q.sel) ? q.sel[0] : q.sel);
    return { focus: focusOf(q), flags: scopeFlags(q), sel, view: q.view === 'map' ? 'map' : 'tree', sort: validSort(q.sort) };
  };
  /** Query entries a link keeps when it changes only the scope: the view and the sort. */
  const keep = (r) => ({ ...(r.view === 'map' ? { view: 'map' } : {}), ...(r.sort !== DEFAULT_SORT ? { sort: r.sort } : {}) });
  const selectedPath = (r) => r.sel || r.focus;

  // ---- data -------------------------------------------------------------------------------------------
  const args = (path, offset) => ({ path, depth: 1, include_subfolders: read().flags.subfolders, limit: PAGE, ...(offset ? { offset } : {}) });

  /**
   * Ask for one level. `append` asks for the next page of a level that is already shown. `refresh` asks again for a level
   * whose figures are from the other "Include subfolders" setting: its rows stay on screen (marked stale) until the answer.
   */
  function request(path, { append = false, refresh = false } = {}) {
    const token = ++seq;
    const prev = groups.get(path);
    const keepPrev = append && prev && prev.status === 'ok' && prev.nextOffset;
    if (keepPrev) groups.set(path, { ...prev, loadingMore: true, token, signal: ctx.signal });
    else if (refresh && prev && prev.status === 'ok') groups.set(path, { ...prev, refreshing: true, token, signal: ctx.signal });
    else groups.set(path, { status: 'loading', token, signal: ctx.signal });
    ctx.ask('structure', args(path, keepPrev ? prev.nextOffset : 0), { strict: true }).then((answer) => {
      if (!alive || (groups.get(path) || {}).token !== token) return;
      const s = parseStructure(dataOf(answer));
      const folders = keepPrev ? [...prev.folders, ...s.folders] : s.folders;
      groups.set(path, { status: 'ok', folders, truncated: s.truncated, nextOffset: s.nextOffset, total: s.total, notes: s.notes, token });
      answersEdges.set(path, keepPrev ? mergeEdges([answersEdges.get(path) || [], s.edges]) : s.edges);
      if (s.hasEdges) edgesKnown = true;
      if (expanded.has(path) && path !== '') ctx.announce(childrenOf(s.folders, path).length + ' folders in ' + path);
    }).catch((err) => {
      if (!alive || (groups.get(path) || {}).token !== token) return;
      if (isAbort(err)) { if (keepPrev || (refresh && prev && prev.status === 'ok')) groups.set(path, { ...prev }); else groups.delete(path); return; } // the route changed under it: update() asks again
      if (err instanceof ToolNotRegisteredError) { unavailable = true; return; }
      groups.set(path, { status: 'error', error: err, token });
    }).finally(() => { if (refresh) refreshing -= 1; if (alive) schedule(); });
  }

  /** Load every level the view needs and has not got yet: the project, the path down to the scope, and the open folders. */
  function ensure() {
    if (unavailable) return;
    const r = read();
    // the folder in view first, then its ancestors from the nearest, then the other open folders: what the person is
    // looking at is right first when the levels are asked again
    const chain = pathChain(r.focus);
    const need = new Set([r.focus, ...chain.slice().reverse(), '', ...expanded]);
    for (const p of need) {
      const g = groups.get(p);
      if (!g || (g.status === 'loading' && g.signal && g.signal.aborted)) request(p);
      else if (g.loadingMore && g.signal && g.signal.aborted) request(p, { append: true });
      else if (g.status === 'ok' && g.stale && (!g.refreshing || (g.signal && g.signal.aborted)) && refreshing < 2) { refreshing += 1; request(p, { refresh: true }); }
    }
  }

  // answers per "Include subfolders" setting, so switching back is instant
  const byFlags = new Map();
  let refreshing = 0;
  /** The setting changed: keep the rows on screen as stale (or restore the answers of that setting), and ask again. */
  function switchFlags(fromKey, toKey) {
    byFlags.set(fromKey, { groups: new Map([...groups].filter(([, g]) => g.status === 'ok' && !g.stale)), edges: new Map(answersEdges), edgesKnown });
    const had = byFlags.get(toKey);
    const old = [...groups];
    groups.clear(); answersEdges.clear(); edgesKnown = false;
    if (had) {
      for (const [k, g] of had.groups) groups.set(k, g);
      for (const [k, e] of had.edges) answersEdges.set(k, e);
      edgesKnown = had.edgesKnown;
    }
    for (const [k, g] of old) if (!groups.has(k) && g.status === 'ok') groups.set(k, { ...g, stale: true, refreshing: false, loadingMore: false });
  }

  function schedule() {
    if (scheduled) return;
    scheduled = true;
    Promise.resolve().then(() => { scheduled = false; if (alive) { ensure(); renderBody(); } });
  }

  // ---- skeleton of the page, rendered at once ----------------------------------------------------------
  const scopeHost = h('div', { class: 'slot fo-scope-host' });
  const actionsHost = h('span', { class: 'slot' });
  const noticeHost = h('div', { class: 'slot' });
  const barHost = h('div', { class: 'fo-bar' });
  const listHost = h('div', { class: 'fo-list' });
  const sideHost = h('aside', { class: 'c g16', aria: { label: 'Selected folder' } });
  const unavailHost = h('div', { class: 'slot' });
  const notesHost = h('div', { class: 'slot' });

  const seg = Segmented({
    items: [{ id: 'tree', label: 'Tree' }, { id: 'map', label: 'Size map' }], selected: read().view, label: 'View',
    onSelect: (id) => ctx.setQuery({ view: id === 'map' ? 'map' : null }),
  });
  const sortLabelEl = h('span', null, sortLabel(read().sort));
  const sortBtn = h('button', { class: 'btn sm', type: 'button', aria: { haspopup: 'menu', expanded: false }, on: { click: toggleSortMenu } }, sortLabelEl, icon('chevronDown', { size: 's' }));
  const sortWrap = h('div', { class: 'r ac g8' }, h('span', { class: 'sub sm' }, 'Sort by'), sortBtn);
  const updatingHost = h('span', { class: 'slot' });
  mount(barHost, h('div', { class: 'r ac g8' }, seg, updatingHost), sortWrap);

  const colHead = h('div', { class: 'fo-head', aria: { hidden: true } },
    h('span', { class: 'lbl f1' }, 'Folder'), h('span', { class: 'lbl tr fo-files' }, 'Files'), h('span', { class: 'lbl tr fo-sym' }, 'Symbols'), h('span', { class: 'lbl tr fo-out' }, 'Calls out'),
    h('span', { class: 'lbl tr fo-in' }, 'Used by'), h('span', { class: 'lbl fo-c-risk' }, 'Risk'), h('span', { class: 'lbl fo-c-test' }, 'Tested'), h('span', { class: 'lbl fo-c-own' }, 'Owners'));
  const listCard = h('section', { class: 'card c f1 fo-card', aria: { label: 'Folders' } }, barHost, h('div', { class: 'fo-scroll' }, colHead, listHost));

  // As in the mock, the notes on what the figures leave out sit under the selected folder, in the right column.
  const bodyHost = h('div', { class: 'fo-body fill' }, h('div', { class: 'c g16 f1 fo-left' }, listCard), h('div', { class: 'c g16 fo-side' }, sideHost, notesHost));
  const page = Page({}, PageHead({
    title: 'Folders and modules',
    sub: 'See how your project is organised, how much depends on each folder, and move into any of them.',
    actions: actionsHost,
  }), noticeHost, bodyHost, unavailHost);
  const root = h('div', { class: 'slot' }, scopeHost, page);

  // ---- menus --------------------------------------------------------------------------------------------
  function toggleSortMenu() {
    if (sortMenu) { sortMenu.close(); return; }
    const r = read();
    sortMenu = openMenu({
      anchor: sortBtn, label: 'Sort by', radio: true,
      items: SORTS.map((s) => ({ id: s.id, label: s.label, checked: s.id === r.sort, onSelect: () => ctx.setQuery({ sort: s.id === DEFAULT_SORT ? null : s.id }) })),
      onClose: () => { sortMenu = null; },
    });
  }

  function pickSibling() {
    if (siblingMenu) { siblingMenu.close(); return; }
    const r = read();
    const anchor = scopeHost.querySelector('button[aria-label="Pick a sibling folder"]');
    if (!anchor) return;
    const parent = parentOf(r.focus);
    const g = groups.get(parent);
    const list = g && g.status === 'ok' ? sortFolders(childrenOf(g.folders, parent), 'name') : [];
    siblingMenu = openMenu({
      anchor, label: r.focus ? 'Folders next to ' + baseName(r.focus) : 'Folders in the project',
      items: list.map((f) => ({ id: f.path, label: f.name, mono: true, current: f.path === r.focus, href: scopeHash('/folders', f.path, keep(r), r.flags) })),
      empty: g && g.status === 'error' ? 'Could not load the folders.' : g && g.status === 'ok' ? 'There are no other folders here.' : 'Still loading folders.',
      onClose: () => { siblingMenu = null; },
    });
  }

  // ---- actions ------------------------------------------------------------------------------------------
  /** Go inside a folder. `merge`: when the click or key that started it just selected the same folder, that entry is replaced, so Back does not stop on the selection. */
  const goInside = (path, { merge = false } = {}) => ctx.setQuery({ focus: path || null, sel: null }, { replace: merge && !!path && normalizePath(parseHash(window.location.hash).query.sel) === path });
  const select = (path) => { const r = read(); ctx.setQuery({ sel: path && path !== r.focus ? path : null }); };

  function toggle(path, open) {
    const want = open === undefined ? !expanded.has(path) : open;
    if (want) { expanded.add(path); if (!groups.has(path)) request(path); } else expanded.delete(path);
    renderBody();
  }
  function retry(parent) { request(parent); renderBody(); }
  function more(parent) { const g = groups.get(parent); if (!g || g.loadingMore) return; request(parent, { append: true }); renderBody(); }

  // ---- rendering ----------------------------------------------------------------------------------------
  function describe(el) {
    return { tag: el.tagName, name: el.getAttribute('aria-label') || (el.getAttribute('aria-labelledby') && document.getElementById(el.getAttribute('aria-labelledby')) ? document.getElementById(el.getAttribute('aria-labelledby')).textContent : '') || el.textContent.trim(), role: el.getAttribute('role') };
  }

  function renderScope() {
    const r = read();
    if (unavailable) { mount(scopeHost); return; }
    const active = document.activeElement;
    const had = scopeHost.contains(active) ? describe(active) : null;
    const bar = ScopeBar({
      path: scopeCrumbs(project, r.focus, { flags: r.flags, extra: keep(r) }),
      onPickSibling: pickSibling,
      includeSubfolders: r.flags.subfolders, includeRepos: r.flags.repos,
      onChange: (key, v) => ctx.setQuery(key === 'subfolders' ? { subfolders: v ? null : '0' } : { repos: v ? '1' : null }),
    });
    mount(scopeHost, bar);
    if (had) {
      const same = [...bar.querySelectorAll('a, button')].find((el) => { const d = describe(el); return d.tag === had.tag && d.name === had.name && d.role === had.role; });
      const target = same || bar.querySelector('b[aria-current]');
      if (target) { if (!target.hasAttribute('tabindex') && target.tagName === 'B') target.setAttribute('tabindex', '-1'); target.focus(); }
    }
  }

  function renderActions() {
    if (unavailable) { mount(actionsHost); return; }
    const r = read();
    const sel = selectedPath(r);
    mount(actionsHost,
      Button({ label: 'View as graph', href: scopeHash('/graph', sel, { lens: 'folders' }, r.flags) }),
      Button({
        label: 'Set as scope', variant: 'primary', disabled: !sel || sel === r.focus,
        title: !sel ? 'Pick a folder first' : sel === r.focus ? 'This folder is already the scope' : undefined,
        onClick: () => goInside(sel),
      }));
  }

  function renderNotice() {
    const r = read();
    const nodes = [];
    if (r.flags.repos && !unavailable) nodes.push(ReposNote());
    const parent = groups.get(parentOf(r.focus));
    if (r.focus && parent && parent.status === 'ok' && !parent.folders.some((f) => f.path === r.focus)) {
      nodes.push(Banner({ tone: 'warn', title: r.focus + ' is not in the index.', actions: [Button({ label: 'Show the whole project', size: 'sm', href: scopeHash('/folders', '', keep(r), r.flags) })] }, ' It may have been renamed, removed, or never had code in it.'));
    }
    mount(noticeHost, nodes);
  }

  function renderBar() {
    const r = read();
    seg.setSelected(r.view);
    sortLabelEl.textContent = sortLabel(r.sort);
    sortWrap.hidden = r.view === 'map';
  }

  function listError(g, retryFn) { return ErrorState({ error: g.error, onRetry: retryFn }); }

  function renderList() {
    const r = read();
    colHead.hidden = r.view === 'map';
    const top = groups.get('');
    if (!top || top.status === 'loading') { mount(listHost, skeletonOn ? SkeletonRows() : null); return; }
    if (top.status === 'error') { mount(listHost, h('div', { class: 'pad' }, listError(top, () => { request(''); renderBody(); }))); return; }
    if (!top.folders.length) {
      mount(listHost, h('div', { class: 'pad' }, EmptyState({ icon: 'folder', title: 'No folders in the index yet', text: 'The index has no files to group. Index the project, then come back here.', action: { label: 'Open Overview', href: '#/' }, center: true })));
      return;
    }
    if (r.view === 'map') { renderMap(r); return; }
    const pos = new Map(); const size = new Map();
    for (const [parent, g] of groups) {
      if (g.status !== 'ok') continue;
      const list = sortFolders(childrenOf(g.folders, parent), r.sort);
      list.forEach((f, i) => { pos.set(f.path, i + 1); size.set(f.path, list.length); });
    }
    const stale = [...groups.values()].some((g) => g.stale);
    listHost.setAttribute('aria-busy', stale ? 'true' : 'false');
    mount(updatingHost, stale ? h('span', { class: 'sub sm', role: 'status' }, 'Updating the figures for “Include subfolders ' + (r.flags.subfolders ? 'on' : 'off') + '”…') : null);
    const tree = Tree({
      rows: visibleRows({ groups, expanded, sort: r.sort }), selected: selectedPath(r), scope: r.focus, label: TREE_LABEL,
      sizes: { setsize: (p) => size.get(p) || 1, pos: (p) => pos.get(p) || 1 },
      onSelect: select, onToggle: toggle, onOpen: (p) => goInside(p, { merge: true }), onRetry: retry, onMore: more,
    });
    mountTree(listHost, tree);
  }

  function renderMap(r) {
    const g = groups.get(r.focus);
    if (!g || g.status === 'loading') { mount(listHost, skeletonOn ? SkeletonRows({ count: 4 }) : null); return; }
    if (g.status === 'error') { mount(listHost, h('div', { class: 'pad' }, listError(g, () => { request(r.focus); renderBody(); }))); return; }
    const inside = childrenOf(g.folders, r.focus);
    if (!inside.length) {
      mount(listHost, h('div', { class: 'pad' }, EmptyState({
        icon: 'folder', title: 'No folders inside ' + (r.focus || 'the project'), text: 'There is nothing to draw here. Go up a level to see this folder next to its neighbours.',
        action: r.focus ? { label: 'Go up one level', href: scopeHash('/folders', parentOf(r.focus), { ...keep(r) }, r.flags) } : undefined, center: true,
      })));
      return;
    }
    mount(listHost, h('div', { class: 'pad c g8' },
      h('p', { class: 'sub sm' }, (r.focus || project) + ': ' + inside.length + (inside.length === 1 ? ' folder' : ' folders') + (g.truncated ? ' (the server stopped at ' + inside.length + ')' : '') + '. Click to select, double-click to go inside.'),
      SizeMap({ folders: inside, selected: selectedPath(r), onSelect: select, onOpen: (p) => goInside(p, { merge: true }) })));
  }

  function renderSide() {
    const r = read();
    const sel = selectedPath(r);
    const folder = sel ? findFolder(groups, sel) : null;
    const loading = sel && !folder && (!groups.get(parentOf(sel)) || groups.get(parentOf(sel)).status === 'loading');
    mount(sideHost, loading
      ? h('section', { class: 'card pad' }, Skeleton({ width: '60%' }))
      : Inspector({ folder, edges: mergeEdges([...answersEdges.values()]), edgesKnown, flags: r.flags }));
  }

  function renderNotes() {
    const notes = [...new Set([...groups.values()].flatMap((g) => (g.status === 'ok' && g.notes) || []))];
    mount(notesHost, notes.length ? h('details', { class: 'card pad fo-notes' }, h('summary', { class: 'b' }, 'What these figures mean'), h('ul', { class: 'fo-notes-list' }, notes.map((n) => h('li', { class: 'sub' }, n)))) : null);
  }

  function renderUnavailable() {
    mount(unavailHost, Card({ pad: true }, NotAvailable({ feature: 'Folders and modules', enabledBy: 'Turns on when the server registers the structure tool.', center: true })));
  }

  function renderBody() {
    if (!alive) return;
    if (unavailable) {
      bodyHost.hidden = true; noticeHost.hidden = true;
      renderUnavailable(); renderScope(); renderActions();
      return;
    }
    bodyHost.hidden = false; noticeHost.hidden = false; mount(unavailHost);
    renderScope(); renderActions(); renderNotice(); renderBar(); renderList(); renderSide(); renderNotes();
    const r = read();
    if (lastFocus !== r.focus) { lastFocus = r.focus; const row = listHost.querySelector('[role="treeitem"][aria-current="true"]'); if (row) row.scrollIntoView({ block: 'nearest' }); }
  }

  function trail() {
    const r = read();
    const items = [{ label: 'Overview', href: '#/' }];
    if (!r.focus) items.push({ label: 'Folders & modules' });
    else items.push({ label: 'Folders & modules', href: scopeHash('/folders', '', keep(r), r.flags) }, { label: baseName(r.focus) });
    ctx.setTrail(items);
    ctx.setTitle(r.focus ? 'Folders & modules · ' + r.focus : 'Folders & modules');
  }

  // ---- Backspace goes up one level -----------------------------------------------------------------------
  const onKey = (e) => {
    if (e.key !== 'Backspace' || e.defaultPrevented || e.metaKey || e.ctrlKey || e.altKey || e.shiftKey) return;
    const t = e.target;
    if (t && (t.isContentEditable || /^(INPUT|TEXTAREA|SELECT)$/.test(t.tagName))) return;
    if (document.querySelector('[role="dialog"], [role="menu"]')) return;
    const { focus } = read();
    if (!focus) return;
    e.preventDefault();
    ctx.setQuery({ focus: parentOf(focus) || null, sel: null });
  };
  document.addEventListener('keydown', onKey);

  // ---- start ----------------------------------------------------------------------------------------------
  function syncExpansion() {
    const r = read();
    const key = String(r.flags.subfolders);
    if (lastFlagsKey !== null && lastFlagsKey !== key) switchFlags(lastFlagsKey, key);
    lastFlagsKey = key;
    for (const p of pathChain(r.focus)) expanded.add(p);
  }

  function begin() {
    syncExpansion();
    trail();
    if (!unavailable) {
      skeletonOn = false;
      clearTimeout(skeletonTimer);
      skeletonTimer = setTimeout(() => { skeletonOn = true; if (alive) renderList(); }, 150);
      ensure();
    }
    renderBody();
  }

  begin();
  projectName().then((name) => { if (alive && name !== project) { project = name; renderScope(); syncRailScope(); } });
  syncRailScope();

  return {
    el: root,
    update(ctx2) {
      ctx = ctx2;
      unavailable = unavailable || !ctx.hasTool('structure');
      begin();
      syncRailScope();
    },
    destroy() {
      alive = false;
      clearTimeout(skeletonTimer);
      document.removeEventListener('keydown', onKey);
      if (sortMenu) sortMenu.close();
      if (siblingMenu) siblingMenu.close();
    },
  };
}
