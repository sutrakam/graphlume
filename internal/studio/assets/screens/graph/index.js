// Graph: the code as boxes and lines, in six lenses. Scope bar, toolbar, canvas, inspector.
// URL: #/graph?lens=folders|functions|impact|matrix|risk|trace &focus=<folder or function> &sel=<id> [&to=<function>] [&conf=] [&links=] [&view=table]
//   Folders, Matrix and Risk read `structure`; Functions, Impact and Trace read definition, callers, callees, impact, trace, tests and owners.
import { h, mount } from '../../core/h.js';
import { loadCss } from '../../core/css.js';
import { icon } from '../../core/icons.js';
import { isAbort, hasPhase, ToolNotRegisteredError } from '../../core/api.js';
import { parseHash, formatHash } from '../../core/router.js';
import { number, plural } from '../../core/format.js';
import {
  Button, ConfidenceBadge, EmptyState, ErrorState, Input, NotAvailable, Segmented, SkeletonLines, Table,
} from '../../components/index.js';
import { createCanvas } from './canvas.js';
import { MenuButton } from './menu.js';
import { ScopeBar } from '../../components/scopebar.js';
import {
  buildFoldersScene, buildFunctionsScene, buildImpactScene, buildMatrixScene, buildRiskScene, buildTraceScene, LINK_KINDS, TIER_WORD, kindBadge,
} from './scenes.js';
import {
  ancestorsOf, baseOf, dirOf, formatRef, moduleFileOf, groupRows, parentOf, parseRef, readDefinition, readImpact, readImpactCounts, readOwners, readProjectName, readRelation,
  readStartPoints, readStructure, readTests, readTrace, riskWord, startPointsSql, symbolArgs,
} from './parse.js';
import { withSeparators } from '../symbol/parse.js';
import { copyImage, copyText, download, fileName, serializeScene, svgToPng } from './export.js';
import { candidatesInspector, folderInspector, folderLinkInspector, fnInspector, hopInspector, outsideInspector, quietInspector, scopeInspector } from './inspector.js';

export const title = 'Graph';

const LENSES = [
  { id: 'folders', label: 'Folders', needs: 'structure' },
  { id: 'functions', label: 'Functions' },
  { id: 'impact', label: 'Impact' },
  { id: 'matrix', label: 'Matrix', needs: 'structure' },
  { id: 'risk', label: 'Risk', needs: 'structure' },
  { id: 'trace', label: 'Trace a path' },
];
const LENS_IDS = LENSES.map((l) => l.id);
const LENS_TOOLS = { functions: ['callers', 'callees'], impact: ['impact'], trace: ['trace'] };
const SYMBOL_LENS = new Set(['functions', 'impact', 'trace']);
const CERTAINTY = [
  { id: '', label: 'Any certainty', hint: 'Low and up' },
  { id: 'medium', label: 'Medium and up' },
  { id: 'high', label: 'High and up' },
  { id: 'exact', label: 'Exact only' },
];
const STRUCTURE_ENABLED_BY = 'Turns on when the server registers the structure tool, which adds up calls between folders.';
const PAGE = 200;

/** The query, normalised. */
export function readQuery(ctx) {
  const one = (k) => { const v = ctx.query[k]; return String((Array.isArray(v) ? v[0] : v) || ''); };
  let lens = one('lens');
  if (!LENS_IDS.includes(lens)) lens = one('focus') ? 'functions' : ctx.hasTool('structure') ? 'folders' : 'functions';
  const conf = one('conf');
  // a folder lens with no folder of its own opens on the chosen scope (?scope=, carried from other screens)
  const scope = one('scope').split('/').filter(Boolean).join('/');
  return {
    lens, scope, focus: one('focus') || (SYMBOL_LENS.has(lens) ? '' : scope), sel: one('sel'), to: one('to'), conf: ['medium', 'high', 'exact'].includes(conf) ? conf : '',
    links: one('links'), view: one('view') === 'table' ? 'table' : 'canvas',
  };
}

/** Start points per folder, kept while the page is open: finding them scans every call edge, which is slow on a big index. */
const startMemo = new Map();
const START_TTL = 5 * 60 * 1000;

const dataKey = (q) => [q.lens, q.focus, q.to, q.conf].join('\u0001');
// A caller that is a file's top-level code has no symbol page: it opens the folder that holds the file (g2 F09)
const hrefSymbol = (ctx, name) => {
  const file = moduleFileOf(name);
  if (file) return ctx.href('/folders', dirOf(file) ? { focus: dirOf(file) } : {});
  return ctx.href(['symbol', name]);
};

export default async function graph(ctx0) {
  await loadCss(new URL('./graph.css', import.meta.url));
  let ctx = ctx0;
  let q = readQuery(ctx);
  let gen = 0;                 // a newer load makes an older one ignore its answer
  let main = 'idle';           // idle | loading | done
  let data = null;             // what the last load produced
  let scene = null;
  let rootName = '';
  const expand = { left: 0, right: 0, rings: {}, folders: 0 };
  const cache = new Map();
  const details = new Map();
  let skeletonTimer = 0;
  let startFolder = '';        // the folder a symbol lens should start in when it has no focus yet
  let lastSymbol = null;       // { focus, dir }: the function a symbol lens showed before switching to a folder lens

  // ---- tool calls ---------------------------------------------------------------------------
  function call(tool, args) {
    const key = tool + '\u0001' + JSON.stringify(args);
    // an answer that arrived is kept for the life of the screen; one still on its way when the view changed was cancelled, so it is asked again
    const hit = cache.get(key);
    if (hit && (hit.done || !hit.signal.aborted)) return hit.promise;
    const promise = ctx.ask(tool, args);
    const entry = { promise, signal: ctx.signal, done: false };
    cache.set(key, entry);
    promise.then(() => { entry.done = true; }, () => { if (cache.get(key) === entry) cache.delete(key); });
    return promise;
  }
  const minArg = () => (q.conf ? { min_confidence: q.conf } : {});

  // ---- DOM: scope bar ------------------------------------------------------------------------
  const scopeEl = h('div', { class: 'gx-scope' }); // holds the shared ScopeBar
  const siblings = MenuButton({
    label: 'Pick a sibling folder', iconOnly: true, ghost: true, heading: 'Folders next to this one',
    items: () => siblingItems(),
  });

  // ---- DOM: toolbar --------------------------------------------------------------------------
  const lensSeg = Segmented({ label: 'Lens', items: LENSES.map((l) => ({ id: l.id, label: l.label })), selected: q.lens, onSelect: (id) => switchLens(id) });
  const tableBtn = Button({ label: 'Table', size: 'sm', pressed: q.view === 'table', title: 'Show the same graph as a table', onClick: () => ctx.setQuery({ view: q.view === 'table' ? null : 'table' }) });
  const certainty = MenuButton({ label: 'Certainty', heading: 'Show links that are', text: () => (q.conf ? `Certainty: ${CERTAINTY.find((c) => c.id === q.conf).label.toLowerCase()}` : 'Certainty'), items: () => CERTAINTY.map((c) => ({ type: 'radio', id: c.id, label: c.label, hint: c.hint, checked: q.conf === c.id, onSelect: () => ctx.setQuery({ conf: c.id || null }) })) });
  const links = MenuButton({ label: 'Links', heading: 'Links to show', items: () => linkItems() });
  const exporter = MenuButton({
    label: 'Export', icon: 'download', heading: 'Export this graph',
    items: () => [
      { type: 'item', label: 'Copy as SVG', onSelect: () => doExport('copy-svg') },
      { type: 'item', label: 'Copy as PNG', onSelect: () => doExport('copy-png') },
      { type: 'item', label: 'Download SVG', onSelect: () => doExport('svg') },
      { type: 'item', label: 'Download PNG', onSelect: () => doExport('png') },
    ],
  });
  const pin = hasPhase(ctx.caps, 'store')
    ? Button({ label: 'Pin view', icon: 'pin', size: 'sm', onClick: () => ctx.toast('Saving a pinned view is not wired to the per-user store yet.') })
    : null;
  const bar = h('div', { class: 'gx-bar' },
    lensSeg,
    h('div', { class: 'gx-tools' }, certainty.root, links.root, h('span', { class: 'vr gx-vr' }), tableBtn, pin, exporter.root));

  // ---- DOM: canvas, floats ----------------------------------------------------------------------
  const canvas = createCanvas({
    label: 'Graph',
    onSelect: (n) => select(n.id),
    onEdge: (e) => selectEdge(e),
    onOpen: (n) => open(n),
    onClear: () => { if (live().sel) ctx.setQuery({ sel: null }); },
  });
  const insightBody = h('div', { class: 'gx-insight-t' });
  const insightNote = h('div', { class: 'sub sm gx-insight-n', hidden: true });
  const insight = h('section', { class: 'float gx-insight', aria: { label: 'What you’re seeing' } }, h('span', { class: 'lbl' }, 'What you’re seeing'), insightBody, insightNote);
  const traceFrom = Input({ label: 'From', class: 'mono gx-in', onEnter: () => runTrace() });
  const traceTo = Input({ label: 'To', class: 'mono gx-in', onEnter: () => runTrace() });
  const traceForm = h('form', { class: 'float gx-trace', hidden: true, aria: { label: 'Trace a path' }, on: { submit: (e) => { e.preventDefault(); runTrace(); } } },
    h('span', { class: 'sub sm' }, 'From'), traceFrom, icon('chevronRight', { size: 's' }), h('span', { class: 'sub sm' }, 'To'), traceTo,
    Button({ label: 'Trace', variant: 'primary', size: 'sm', type: 'submit' }));
  const legend = h('div', { class: 'float gx-legend', role: 'group', aria: { label: 'Legend' } });
  const zoom = h('div', { class: 'gx-zoom' },
    Button({ label: 'Zoom in', icon: 'plus', iconOnly: true, onClick: () => canvas.zoomIn() }),
    Button({ label: 'Zoom out', icon: 'minus', iconOnly: true, onClick: () => canvas.zoomOut() }),
    Button({ label: 'Fit to screen', icon: 'fit', iconOnly: true, onClick: () => canvas.fit() }));
  const minimap = h('div', { class: 'float gx-minimap', role: 'group', aria: { label: 'Minimap' } }, canvas.minimap);
  const hint = h('p', { class: 'gx-vh', id: 'gx-help' }, 'Arrow keys move between boxes. Enter selects a box. Shift and Enter opens it. Backspace goes up one level. F fits the graph. Keys 1 to 6 change the lens.');
  const stage = h('div', { class: 'gx-stage dotbg' }, canvas.svg, insight, legend, zoom, minimap);
  canvas.svg.setAttribute('aria-describedby', 'gx-help');
  const twin = h('div', { class: 'gx-twin', hidden: true });
  const state = h('div', { class: 'gx-state', hidden: true });
  const area = h('div', { class: 'gx-area' }, stage, twin, state, traceForm);
  const main$ = h('section', { class: 'gx-main', aria: { label: 'Graph canvas' } }, bar, area);

  // ---- DOM: inspector -----------------------------------------------------------------------------
  const side = h('aside', { class: 'gx-side', aria: { label: 'Details of the selected item' } });
  const root = h('div', { class: 'gx' }, h('h1', { class: 'h1 gx-vh' }, 'Graph'), hint, scopeEl, h('div', { class: 'gx-body' }, main$, side));

  // ---- navigation helpers ---------------------------------------------------------------------------
  // The address bar is the truth. A key pressed between the hash changing and the router telling this screen must not be dropped.
  const live = () => readQuery({ query: parseHash(window.location.hash).query, hasTool: ctx.hasTool });
  function set(partial, opts) {
    // A focus without a lens reads as a function (readQuery), so a folder opened from a view whose address has no lens yet would
    // dead-end on "No function named …". Whenever the focus changes the lens is written too.
    const p = partial && Object.prototype.hasOwnProperty.call(partial, 'focus') && !Object.prototype.hasOwnProperty.call(partial, 'lens') ? { ...partial, lens: live().lens } : partial;
    ctx.setQuery(p, opts);
  }
  function select(id) { set({ sel: id }); ctx.announce(`Selected ${id}`); }
  function selectEdge(e) {
    set({ sel: e.other || e.id }); // in Functions a line stands for the box at its other end
  }
  function open(n) {
    const o = n.open;
    if (!o) return;
    if (o.type === 'symbol' && moduleFileOf(o.name)) { const d = dirOf(moduleFileOf(o.name)); ctx.navigate('/folders', d ? { focus: d } : {}); return; }
    if (o.type === 'symbol') ctx.navigate(['symbol', o.name]);
    else if (o.type === 'folder') set({ focus: o.path, sel: null });
    else if (o.type === 'expand') expandMore(o);
  }
  function expandMore(o) {
    if (q.lens === 'functions') {
      const side$ = o.side === 'L' ? 'left' : 'right';
      expand[side$] = (expand[side$] || 6) + 25;
      growRows(o.side === 'L' ? 'callers' : 'callees', expand[side$]).then(() => showScene(true));
      return;
    }
    if (q.lens === 'impact') {
      expand.rings[o.ring] = (expand.rings[o.ring] || 36) + 50;
      if (data && data.impact && !data.impact.complete) { growImpact().then(() => showScene(true), () => {}); return; }
    }
    if (q.lens === 'folders') expand.folders = (expand.folders || 60) + 60;
    if (q.lens === 'risk') expand.folders = (expand.folders || 100) + 100;
    showScene(true);
  }
  async function growRows(which, want) {
    const rel = data && data[which];
    if (!rel) return;
    while (rel.rows.length < want && rel.rows.length < rel.total) {
      const a = await ctx.ask(which, { ...data.focus.args, limit: PAGE, offset: rel.rows.length, ...minArg() });
      const next = readRelation(a);
      if (!next.rows.length) break;
      rel.rows.push(...next.rows);
    }
    rel.complete = rel.rows.length >= rel.total;
  }
  /** The next page of the impact answer, merged into the one on screen (the rings and the table then show more). */
  async function growImpact() {
    const imp = data && data.impact;
    if (!imp || imp.complete) return;
    const f = data.focus;
    const next = readImpact(await ctx.ask('impact', { symbol: f.args.name, path: f.args.path, line: f.args.line, limit: PAGE, offset: imp.rows.length, min_confidence: q.conf || 'low' }));
    if (!next.rows.length || data.impact !== imp) { imp.complete = true; return; }
    imp.rows.push(...next.rows); imp.direct.push(...next.direct); imp.indirect.push(...next.indirect); imp.dispatch.push(...next.dispatch);
    imp.complete = imp.rows.length >= imp.total;
  }
  function up() {
    if (SYMBOL_LENS.has(q.lens)) {
      const dir = data && data.focus ? dirOf(data.focus.path) : '';
      set({ lens: 'folders', focus: dir || null, sel: null, to: null });
      return;
    }
    const here = live().focus;
    if (!here) { ctx.announce('Already at the top of the project.'); return; }
    // up from a top-level folder is the whole project: the scope, which would open that folder again, goes too
    set({ focus: parentOf(here) || null, sel: null, ...(parentOf(here) ? {} : { scope: null, subfolders: null, repos: null }) });
  }
  function switchLens(id) {
    const now = live();
    if (id === now.lens) return;
    const toSymbol = SYMBOL_LENS.has(id);
    const fromSymbol = SYMBOL_LENS.has(now.lens);
    const base = { lens: id, sel: null, to: id === 'trace' ? now.to || null : null, links: null };
    if (toSymbol === fromSymbol) { set(base); return; }
    if (fromSymbol) {
      const dir = data && data.focus ? dirOf(data.focus.path) : '';
      if (now.focus) lastSymbol = { focus: now.focus, dir };
      set({ ...base, focus: dir || null });
      return;
    }
    // Back to a symbol lens from the folder the last function lives in, with no other folder picked: the same function again,
    // not the most-called one in that folder (a round trip must not swap what was being looked at).
    const picked = now.sel && !now.sel.includes('>') ? now.sel : '';
    if (lastSymbol && (!picked || picked === lastSymbol.dir) && (now.focus || '') === lastSymbol.dir) {
      set({ ...base, focus: lastSymbol.focus });
      return;
    }
    // folder lens -> symbol lens: start from the most-called function in the folder that was selected, or the one being looked at.
    // The lookup happens when the lens loads (startFolder), not here, so a key pressed while another view is still arriving is never lost.
    const selected = live().sel && !live().sel.includes('>') ? live().sel : '';
    startFolder = selected || live().focus || '';
    set({ ...base, focus: null });
  }
  function runTrace() {
    const from = traceFrom.input.value.trim(); const to = traceTo.input.value.trim();
    if (!from || !to) { ctx.announce('Fill in both ends first.'); (!from ? traceFrom : traceTo).input.focus(); return; }
    set({ focus: from, to, sel: null });
  }

  // ---- menus -----------------------------------------------------------------------------------------
  function linkSet() { return q.links && q.links !== 'all' && !q.links.startsWith('top') && q.links !== 'first' ? new Set(q.links.split(',').filter(Boolean)) : null; }
  function linkItems() {
    if (q.lens === 'functions' || q.lens === 'impact') {
      const kinds = LINK_KINDS[q.lens];
      const cur = linkSet() || new Set(kinds.map((k) => k.id));
      return kinds.map((k) => ({
        type: 'check', id: k.id, label: k.label, checked: cur.has(k.id),
        onSelect: () => {
          const next = new Set(cur);
          if (next.has(k.id)) next.delete(k.id); else next.add(k.id);
          if (!next.size) { ctx.announce('Keep at least one kind of link.'); return; }
          set({ links: next.size === kinds.length ? null : [...next].join(',') });
        },
      }));
    }
    if (q.lens === 'folders' || q.lens === 'matrix') {
      return [['', 'All links'], ['top25', 'The strongest 25'], ['top10', 'The strongest 10']].map(([id, label]) => ({ type: 'radio', id, label, checked: (q.links || '') === id || (!id && !q.links), onSelect: () => set({ links: id || null }) }));
    }
    if (q.lens === 'trace') {
      return [['', 'All shortest routes'], ['first', 'Only the first route']].map(([id, label]) => ({ type: 'radio', id, label, checked: (q.links || '') === id, onSelect: () => set({ links: id || null }) }));
    }
    return [{ type: 'note', label: 'Risk shows how big each folder is and how risky it is to change. It has no lines to filter.' }];
  }
  function siblingItems() {
    const path = SYMBOL_LENS.has(q.lens) ? dirOf((data && data.focus && data.focus.path) || '') : q.focus;
    if (!ctx.hasTool('structure')) return [{ type: 'note', label: 'Folder lists need the structure tool, which this server does not have yet.' }];
    if (!path) return [{ type: 'note', label: 'You are at the top of the project. There are no folders next to it.' }];
    const entry = siblingCache.get(path);
    if (!entry) {
      loadSiblings(path);
      return [{ type: 'note', label: 'Loading folders…' }];
    }
    if (!entry.length) return [{ type: 'note', label: 'No other folders here.' }];
    return entry.map((f) => ({ type: 'radio', id: f.path, label: f.name, checked: f.path === path, onSelect: () => set({ lens: SYMBOL_LENS.has(q.lens) ? 'folders' : q.lens, focus: f.path, sel: null, to: null }) }));
  }
  const siblingCache = new Map();
  async function loadSiblings(path) {
    try {
      const parent = parentOf(path);
      const s = readStructure(await call('structure', { path: parent, depth: 1, include_subfolders: true, limit: 200, owners: false }));
      siblingCache.set(path, s.folders.sort((a, b) => a.name.localeCompare(b.name)));
      siblings.refresh();
    } catch (err) { if (!isAbort(err)) { siblingCache.set(path, []); siblings.refresh(); } }
  }

  // ---- export ------------------------------------------------------------------------------------------
  async function doExport(kind) {
    const rendered = canvas.rendered();
    if (!scene || !rendered) { ctx.toast('There is nothing to export yet.', { tone: 'warn' }); return; }
    const out = serializeScene(scene, rendered.world, { title: `GraphLume ${q.lens} graph` });
    const name = (ext) => fileName([q.lens, q.focus && baseOf(q.focus)], ext);
    try {
      if (kind === 'svg') { download(name('svg'), out.markup, 'image/svg+xml'); ctx.toast('Saved the graph as SVG.', { tone: 'ok' }); return; }
      if (kind === 'copy-svg') {
        ctx.toast((await copyText(out.markup)) ? 'Copied the graph as SVG.' : 'Your browser did not allow copying. Use Download SVG instead.', { tone: 'ok' });
        return;
      }
      const png = await svgToPng(out.markup, out.width, out.height);
      if (kind === 'png') { download(name('png'), png, 'image/png'); ctx.toast('Saved the graph as PNG.', { tone: 'ok' }); return; }
      ctx.toast((await copyImage(png)) ? 'Copied the graph as PNG.' : 'Your browser cannot copy images. Use Download PNG instead.', { tone: 'ok' });
    } catch (err) { ctx.toast(err && err.message ? err.message : 'The export failed.', { tone: 'crit' }); }
  }

  // ---- loading ----------------------------------------------------------------------------------------
  function showState(node) {
    clearTimeout(skeletonTimer);
    mount(state, node);
    state.hidden = false; stage.classList.add('is-off'); twin.hidden = true;
  }
  function hideState() { state.hidden = true; mount(state); stage.classList.remove('is-off'); }
  function skeletonSoon() {
    clearTimeout(skeletonTimer);
    skeletonTimer = setTimeout(() => { if (main === 'loading') showState(h('div', { class: 'gx-skel card pad' }, SkeletonLines({ widths: ['40%', '90%', '70%', '80%'], label: 'Loading the graph' }))); }, 150);
  }

  async function startPoints(folder) {
    const hit = startMemo.get(folder);
    if (hit && Date.now() - hit.at < START_TTL) return hit.pts;
    const pts = readStartPoints(await call('graph', { query: startPointsSql(folder), limit: 8 }));
    startMemo.set(folder, { at: Date.now(), pts });
    return pts;
  }
  async function startPoint(folder = '') {
    if (!ctx.hasTool('graph')) return [];
    try {
      const inFolder = folder ? await startPoints(folder) : [];
      return inFolder.length ? inFolder : await startPoints('');
    } catch (err) { if (isAbort(err)) throw err; return []; }
  }

  /** The function the symbol lenses are about. Returns { kind: 'ok', focus } or a state to show. */
  async function resolveFocus(text) {
    const ref = parseRef(text);
    const d = readDefinition(await call('definition', symbolArgs(ref)));
    if (d.ambiguous) return { kind: 'ambiguous', name: ref.name, candidates: d.candidates, side: 'focus' };
    if (!d.def) return { kind: 'notfound', name: ref.name };
    const def = d.def;
    return { kind: 'ok', focus: { id: text, name: def.qname || ref.name, path: def.path, line: def.line, def, args: { name: def.qname || ref.name, path: def.path, line: def.line } } };
  }

  async function loadMain() {
    const my = ++gen;
    main = 'loading';
    details.clear();
    skeletonSoon();
    try {
      const out = SYMBOL_LENS.has(q.lens) ? await loadSymbolLens() : await loadFolderLens();
      if (my !== gen) return;
      if (out.kind === 'redirect') return;
      data = out; main = 'done';
      present(false);
    } catch (err) {
      if (isAbort(err) || my !== gen) return;
      main = 'idle';
      data = null;
      if (err instanceof ToolNotRegisteredError) showState(NotAvailable({ feature: `Graph · ${LENSES.find((l) => l.id === q.lens).label}`, enabledBy: err.tool === 'structure' ? STRUCTURE_ENABLED_BY : `Turns on when the server registers the ${err.tool} tool.`, center: true }));
      else showState(h('div', { class: 'gx-err' }, ErrorState({ error: err, onRetry: () => loadMain() })));
      renderScope(); renderInspector();
    }
  }

  async function loadFolderLens() {
    if (!ctx.hasTool('structure')) return { kind: 'na' };
    // The boxes and lines do not need the owners, which cost a walk of the history: the canvas is drawn from the quick answer
    // and the owners (shown only in the inspector) follow in a second call (g2 F08)
    const args = { path: q.focus, depth: 1, include_subfolders: true, limit: 500, ...minArg() };
    const s = readStructure(await call('structure', { ...args, owners: false }));
    if (!rootName) rootName = await projectName();
    const out = { kind: 'ok', structure: s, focus: null };
    call('structure', args).then((a) => {
      const byPath = new Map(readStructure(a).folders.map((f) => [f.path, f.owners]));
      for (const f of s.folders) if (byPath.has(f.path)) f.owners = byPath.get(f.path);
      if (data === out) renderInspector();
    }, () => {});
    return out;
  }
  async function projectName() {
    try { return readProjectName(await call('overview', {})) || ''; } catch (err) { if (isAbort(err)) throw err; return ''; }
  }

  async function loadSymbolLens() {
    // the capabilities say which tools this server has: a lens whose tool is missing says so without asking (g2 F17)
    const need = ['definition', ...(LENS_TOOLS[q.lens] || [])].find((t) => !ctx.hasTool(t));
    if (need) return { kind: 'na', tool: need };
    if (!rootName) projectName().then((n) => { if (n) { rootName = n; renderScope(); } }, () => {});
    let text = q.focus;
    if (!text) {
      const from = startFolder || q.scope; startFolder = '';
      const pts = await startPoint(from);
      if (!pts.length) return { kind: 'picker', suggestions: [], why: ctx.hasTool('graph') ? 'The index holds no functions that call each other yet.' : 'This server cannot suggest a starting point.' };
      set({ focus: pts[0].qname }, { replace: true });
      return { kind: 'redirect' };
    }
    const r = await resolveFocus(text);
    if (r.kind !== 'ok') return r;
    const f = r.focus;
    if (q.lens === 'functions') {
      const [a, b] = await Promise.all([call('callers', { ...f.args, limit: PAGE, ...minArg() }), call('callees', { ...f.args, limit: PAGE, ...minArg() })]);
      return { kind: 'ok', focus: f, callers: readRelation(a), callees: readRelation(b) };
    }
    if (q.lens === 'impact') {
      const imp = readImpact(await call('impact', { symbol: f.args.name, path: f.args.path, line: f.args.line, limit: PAGE, min_confidence: q.conf || 'low' }));
      return { kind: 'ok', focus: f, impact: imp };
    }
    // trace
    if (!q.to) {
      let ideas = [];
      try { ideas = groupRows(readRelation(await call('callees', { ...f.args, limit: 24 })).rows).slice(0, 8).map((g) => g.name); } catch (err) { if (isAbort(err)) throw err; }
      return { kind: 'trace-form', focus: f, ideas };
    }
    const from = parseRef(text); const to = parseRef(q.to);
    const args = { from: from.name, to: to.name, ...minArg() };
    if (from.path) { args.from_path = from.path; if (from.line) args.from_line = from.line; } else { args.from = f.args.name; args.from_path = f.args.path; args.from_line = f.args.line; }
    if (to.path) { args.to_path = to.path; if (to.line) args.to_line = to.line; }
    const tr = readTrace(await call('trace', args));
    if (tr.ambiguous) {
      const side = /Pass the (from|to)_path/.exec(tr.summary || tr.text || '');
      const d = readDefinition({ result: { items: tr.items }, text: '' });
      return { kind: 'ambiguous', name: side && side[1] === 'to' ? to.name : from.name, candidates: d.candidates, side: side ? side[1] : 'from', focus: f };
    }
    if (!tr.found) return { kind: 'no-route', focus: f, trace: tr, to: to.name };
    return { kind: 'ok', focus: f, trace: tr, to };
  }

  // ---- scenes ---------------------------------------------------------------------------------------------
  function buildScene() {
    const l = linkSet();
    switch (q.lens) {
      case 'functions': return buildFunctionsScene(data, { expandLeft: expand.left || 6, expandRight: expand.right || 6, links: l });
      case 'impact': return buildImpactScene(data, { expand: expand.rings, links: l });
      case 'trace': return buildTraceScene({ from: { name: data.focus.name }, to: { name: data.to.name }, trace: data.trace }, { firstOnly: q.links === 'first' });
      case 'folders': return buildFoldersScene({ focus: q.focus, structure: data.structure }, { expand: expand.folders || 60, links: q.links });
      case 'matrix': return buildMatrixScene({ focus: q.focus, structure: data.structure }, { links: q.links });
      default: return buildRiskScene({ focus: q.focus, structure: data.structure }, { expand: expand.folders || 100 });
    }
  }

  function syncTraceForm() {
    traceForm.hidden = q.lens !== 'trace';
    if (q.lens === 'trace' && document.activeElement !== traceFrom.input && document.activeElement !== traceTo.input) {
      traceFrom.input.value = q.focus; traceTo.input.value = q.to;
    }
  }

  function present(keepView) {
    if (!data) return;
    syncControls();
    syncTraceForm();
    const d = data;
    if (d.kind === 'na') {
      scene = null;
      showState(NotAvailable({ feature: `Graph · ${LENSES.find((l) => l.id === q.lens).label}`, enabledBy: d.tool && d.tool !== 'structure' ? `Turns on when the server registers the ${d.tool} tool.` : STRUCTURE_ENABLED_BY, center: true }));
    } else if (d.kind === 'picker' || d.kind === 'notfound' || d.kind === 'ambiguous' || d.kind === 'no-route' || d.kind === 'trace-form') {
      scene = null;
      showState(pickerState(d));
    } else if (d.kind === 'ok') {
      const empty = (q.lens === 'folders' || q.lens === 'matrix' || q.lens === 'risk') && d.structure.folders.length === 0;
      if (empty) {
        scene = null;
        showState(EmptyState({
          icon: 'folder', title: q.focus ? `No folders inside ${baseOf(q.focus)}` : 'No folders were found', center: true,
          text: q.focus ? 'This folder holds files but no other folders. Look at the functions in it instead.' : 'The index has no folders yet. Run the indexer, then reload.',
          action: q.focus ? { label: 'Go up one level', onClick: () => up() } : undefined,
        }));
      } else { showScene(keepView); }
    }
    renderScope(); renderTrail(); renderInspector();
  }

  function pickerState(d) {
    const wrap = h('div', { class: 'gx-pick card pad c g12' });
    const input = Input({ label: 'Function name', placeholder: 'For example PaymentService.Capture', onEnter: (v) => v.trim() && set({ focus: v.trim(), to: null, sel: null }) });
    const go = () => { const v = input.input.value.trim(); if (v) set({ focus: v, to: null, sel: null }); };
    if (d.kind === 'ambiguous') {
      const side = d.side === 'to' ? 'to' : 'focus';
      wrap.append(h('h2', { class: 'h2' }, `Several functions are named ${d.name}`), h('p', { class: 'sub sm' }, 'Pick the one you mean.'),
        h('div', { class: 'c gx-cands' }, d.candidates.map((c) => h('a', { class: 'row-i gx-cand', href: ctx.href('/graph', { ...queryNow(), [side === 'to' ? 'to' : 'focus']: formatRef(c.qname || c.name, c.path, c.line), sel: null }) },
          h('span', { class: 'c f1' }, h('span', { class: 'mono b ell' }, c.qname || c.name), h('span', { class: 'sub sm ell' }, `${c.path}:${c.line} · ${c.why.split(';')[0]}`)), icon('chevronRight', { size: 's' })))));
      return wrap;
    }
    if (d.kind === 'no-route') {
      const env = d.trace;
      wrap.append(h('h2', { class: 'h2' }, `No route found to ${d.to}`), h('p', { class: 'sub sm' }, env.summary), env.notes.map((n) => h('p', { class: 'sub sm' }, n)));
      return wrap;
    }
    if (d.kind === 'trace-form') {
      wrap.append(h('h2', { class: 'h2' }, 'Where should the path end?'), h('p', { class: 'sub sm' }, `Type the function to reach in the To box above, then press Trace. These are some of the functions ${d.focus.name} calls:`),
        h('div', { class: 'r g8 w' }, d.ideas.map((n) => h('button', { class: 'btn sm mono', type: 'button', on: { click: () => set({ to: n, sel: null }) } }, n))));
      if (!d.ideas.length) wrap.append(h('p', { class: 'sub sm' }, `${d.focus.name} does not call anything the index could bind, so there is nothing to suggest.`));
      return wrap;
    }
    wrap.append(h('h2', { class: 'h2' }, d.kind === 'notfound' ? `No function named ${d.name}` : 'Pick a function to start from'),
      h('p', { class: 'sub sm' }, d.kind === 'notfound' ? 'The index has no definition under that exact name. Check the spelling, or search with ⌘K.' : d.why || 'Type a function name, or pick one of the most called.'),
      h('div', { class: 'r g8' }, input, Button({ label: 'Show it', variant: 'primary', size: 'sm', onClick: go })));
    if (d.suggestions && d.suggestions.length) wrap.append(h('div', { class: 'r g8 w' }, d.suggestions.map((s) => h('button', { class: 'btn sm mono', type: 'button', on: { click: () => set({ focus: s.qname }) } }, s.qname))));
    return wrap;
  }
  const queryNow = () => { const o = { lens: q.lens }; if (q.focus) o.focus = q.focus; if (q.to) o.to = q.to; if (q.conf) o.conf = q.conf; return o; };

  function showScene(keepView) {
    hideState();
    scene = buildScene();
    const active = document.activeElement;
    const hadFocus = !!active && active !== document.body && canvas.svg.contains(active);
    canvas.setScene(scene, { keepView: keepView && !!canvas.scene() });
    insightBody.textContent = scene.insight || '';
    insightNote.textContent = scene.note || '';
    insightNote.hidden = !scene.note;
    renderLegend();
    renderTwin();
    applyView();
    paintSelection();
    // the box that had focus was redrawn: put focus on the selected box (or the first one) instead of dropping it on the page body
    if (hadFocus && !canvas.svg.contains(document.activeElement) && q.view !== 'table') canvas.focusSelected();
  }

  function applyView() {
    const table = q.view === 'table' && !!scene;
    stage.hidden = table;
    twin.hidden = !table;
    root.classList.toggle('is-table', table);
  }

  function renderLegend() {
    if (q.lens === 'risk') {
      mount(legend, ['low', 'medium', 'high'].map((r) => h('span', { class: 'r ac g8 sm ink2' }, h('span', { class: `gx-sw r-${r}` }), `${riskWord(r)} risk`)));
      return;
    }
    const sample = (t) => h('svg', { width: 26, height: 8, 'aria-hidden': 'true' }, h('path', { class: `gx-lg t-${t}`, d: 'M0 4h26' }));
    mount(legend, ['exact', 'high', 'medium', 'low'].map((t) => h('span', { class: 'r ac g8 sm ink2' }, sample(t), TIER_WORD[t])));
  }

  // ---- the table twin ---------------------------------------------------------------------------------------------
  function linkHref(value, lens) {
    if (!value) return '';
    if (SYMBOL_LENS.has(lens)) return hrefSymbol(ctx, value);
    return ctx.href('/graph', { lens: q.lens, focus: value });
  }
  function cell(col, row) {
    const v = row[col.key];
    switch (col.type) {
      case 'link': {
        const target = row[col.key + 'Href'];
        const href = linkHref(target, q.lens);
        return href ? h('a', { class: 'lnk mono', href }, v) : h('span', { class: 'mono' }, v);
      }
      case 'tier': return ConfidenceBadge({ grade: v });
      case 'where': return h('span', { class: 'mono mut', title: row.whereTitle || v }, v);
      default: return typeof v === 'number' ? number(v) : v;
    }
  }
  const TWIN_PAGE = 200;
  const twinShown = new Map();   // caption -> how many rows are listed (long tables are paged so the page stays fast)
  function renderTwin() {
    if (!scene) return;
    const blocks = scene.table.groups.map((g) => {
      const selRow = g.rows.find((r) => r.selId && r.selId === q.sel);
      const shown = Math.min(g.rows.length, twinShown.get(g.caption) || TWIN_PAGE);
      const rows = g.rows.slice(0, shown);
      const keepSel = selRow && !rows.includes(selRow) ? [...rows, selRow] : rows;
      return h('section', { class: 'card c gx-tcard', aria: { label: g.caption } },
        h('div', { class: 'card-h' }, h('div', { class: 'card-h-title' }, h('h2', { class: 'h2' }, g.caption), h('span', { class: 'sub sm' }, plural(g.rows.length, 'row')))),
        h('div', { class: 'tbl-wrap' }, Table({
          caption: g.caption, dense: true, rows: keepSel, rowKey: g.rowKey, selectedKey: selRow ? g.rowKey(selRow) : undefined,
          columns: g.columns.map((c) => ({ key: c.key, label: c.label, align: c.align, mono: c.mono, render: (r) => cell(c, r) })),
          onRowActivate: (r) => { if (r.selId) select(r.selId); },
        })),
        shown < g.rows.length ? h('div', { class: 'r ac jb g8 gx-more-row' }, h('span', { class: 'sub sm' }, `Showing ${number(shown)} of ${number(g.rows.length)}. Long tables are paged so this page stays fast.`),
          Button({ label: `Show ${number(Math.min(TWIN_PAGE, g.rows.length - shown))} more`, size: 'sm', onClick: () => { twinShown.set(g.caption, shown + TWIN_PAGE); renderTwin(); } })) : null);
    });
    const more = [];
    if (q.lens === 'functions' && data) {
      for (const [which, label] of [['callers', 'callers'], ['callees', 'called functions']]) {
        const rel = data[which];
        if (!rel.complete) more.push(h('div', { class: 'r ac jb g8 gx-more-row' }, h('span', { class: 'sub sm' }, `Showing ${number(rel.rows.length)} of ${number(rel.total)} ${label}. Long lists are paged so this page stays fast.`),
          Button({ label: `Show more ${label}`, size: 'sm', onClick: async () => { await growRows(which, rel.rows.length + PAGE); showScene(true); } })));
      }
    }
    if (q.lens === 'impact' && data && data.impact && !data.impact.complete) {
      const imp = data.impact;
      more.push(h('div', { class: 'r ac jb g8 gx-more-row' }, h('span', { class: 'sub sm' }, `Showing ${number(imp.rows.length)} of ${number(imp.total)} functions a change could reach. Long lists are paged so this page stays fast.`),
        Button({ label: 'Show more', size: 'sm', onClick: async () => { try { await growImpact(); } catch (err) { if (!isAbort(err)) ctx.toast('Could not load more. Try again.', { tone: 'warn' }); } showScene(true); } })));
    }
    mount(twin, blocks, more.length ? h('div', { class: 'card pad c g8' }, more) : null);
  }

  // ---- selection and the inspector -----------------------------------------------------------------------------------
  function selectionNow() {
    if (!scene) return null;
    const id = q.sel;
    if (!id) return null;
    const n = scene.nodes.find((x) => x.id === id && !x.noSelect && !x.decorative);
    if (n) return { type: 'node', node: n };
    const e = scene.edges.find((x) => x.id === id) || null;
    if (e) return { type: 'edge', edge: e };
    if (q.lens === 'matrix' && id.includes('>')) return null;
    return { type: 'loose', id };
  }
  function paintSelection() {
    const s = selectionNow();
    const edgeId = s && s.type === 'edge' ? s.edge.id : linkEdgeFor(s);
    canvas.select(q.sel, edgeId || '');
  }
  function linkEdgeFor(s) {
    if (!s || s.type !== 'node' || !scene) return '';
    const f = data && data.focus;
    if (!f) return '';
    const hit = scene.edges.find((e) => e.id === `${s.node.id}>${f.id}` || e.id === `${f.id}>${s.node.id}`);
    return hit ? hit.id : '';
  }

  function renderTrail() {
    const label = q.focus ? (SYMBOL_LENS.has(q.lens) && data && data.focus ? data.focus.name : baseOf(q.focus)) : '';
    ctx.setTrail([{ label: 'Overview' }, { label: 'Graph' }, ...(label ? [{ label }] : [])]);
  }

  function unseenOf(env, extra = []) {
    if (!env) return { state: 'ready', lead: '', more: extra };
    const lead = env.reliability && env.reliability.level && env.reliability.level !== 'good' ? env.reliability.lead || '' : '';
    // the clause about how many rows were returned is about the request, not about what could not be seen
    const reason = env.truncatedReason ? env.truncatedReason.replace(/showing rows[^;]*;\s*/i, '').trim() : '';
    const more = [...(reason ? [`The walk stopped early: ${reason.replace(/\.$/, '')}.`] : []), ...extra];
    return { state: 'ready', lead: withSeparators(lead), more: more.map(withSeparators) };
  }

  /** Details of one function: definition, what depends on it, tests, owners. Loaded once per function, on demand. */
  function detailFor(ref) {
    const key = [ref.name, ref.path || '', ref.line || ''].join('\u0001');
    let d = details.get(key);
    if (d && (d.state !== 'loading' || !d.signal.aborted)) return d;
    d = { key, signal: ctx.signal, state: 'loading', def: null, candidates: null, impact: null, tests: null, owners: null };
    details.set(key, d);
    (async () => {
      try {
        const dr = readDefinition(await call('definition', symbolArgs(ref)));
        if (dr.ambiguous) { d.candidates = dr.candidates; d.state = 'ambiguous'; repaintIf(key); return; }
        d.def = dr.def;
        const a = dr.def ? { name: dr.def.qname || ref.name, path: dr.def.path, line: dr.def.line } : symbolArgs(ref);
        const [imp, tst, own, cin, cout] = await Promise.allSettled([
          call('impact', { symbol: a.name, path: a.path, line: a.line, limit: 50, min_confidence: q.conf || 'low' }),
          call('tests', { symbol: a.name, path: a.path, line: a.line, limit: 5 }),
          call('owners', { symbol: a.name, path: a.path, line: a.line, limit: 3 }),
          call('callers', { name: a.name, path: a.path, line: a.line, limit: 1, ...minArg() }),
          call('callees', { name: a.name, path: a.path, line: a.line, limit: 1, ...minArg() }),
        ]);
        for (const r of [imp, tst, own, cin, cout]) if (r.status === 'rejected' && isAbort(r.reason)) return; // a newer view took over: it will ask again
        d.callerTotal = cin.status === 'fulfilled' ? readRelation(cin.value).total : null;
        d.calleeTotal = cout.status === 'fulfilled' ? readRelation(cout.value).total : null;
        d.impact = imp.status === 'fulfilled' ? readImpact(imp.value) : null;
        d.impactCounts = d.impact ? readImpactCounts(d.impact.summary) : null;
        d.tests = tst.status === 'fulfilled' ? readTests(tst.value) : null;
        d.owners = own.status === 'fulfilled' ? readOwners(own.value) : null;
        d.state = 'ready';
        repaintIf(key);
      } catch (err) { if (isAbort(err)) return; d.state = 'failed'; repaintIf(key); }
    })();
    return d;
  }
  let inspecting = '';
  function repaintIf(key) { if (inspecting === key) renderInspector(); }

  function fnLink(node, f) {
    if (!node || !node.evidence || !f || node.id === f.id) return null;
    const ev = node.evidence;
    if (node.linkKind) {
      // Impact: the dots are what a change reaches. A direct one calls the focus; an indirect one reaches it through others; an interface one is not a call at all.
      const direct = node.linkKind === 'direct';
      return {
        from: node.label, to: f.name, tier: node.linkKind === 'dispatch' ? '' : node.tier,
        why: direct ? ev.why : node.linkKind === 'dispatch' ? 'Reached through an interface. No call site is proved to take that path.' : ev.why,
        count: 1, evidence: direct && ev.line ? { path: ev.path, line: ev.line, label: `${baseOf(ev.path)}:${ev.line}`, href: hrefSymbol(ctx, node.label) } : null,
      };
    }
    const fromCaller = scene.edges.some((e) => e.id === `${node.id}>${f.id}`);
    const from = fromCaller ? node.label : f.name; const to = fromCaller ? f.name : node.label;
    return {
      from, to, tier: node.tier, why: ev.why, count: ev.sites,
      evidence: { path: ev.path, line: ev.line, label: `${baseOf(ev.path)}:${ev.line}`, href: hrefSymbol(ctx, fromCaller ? node.label : f.name) },
    };
  }

  function fnModel(ref, name, badge, link, focusNode) {
    const det = detailFor(ref);
    inspecting = det.key;
    if (det.state === 'ambiguous') {
      return { ambiguous: true, name, candidates: det.candidates.map((c) => ({ label: c.qname || c.name, path: c.path, sub: `${c.path}:${c.line}`, href: ctx.href('/graph', { ...queryNow(), focus: formatRef(c.qname || c.name, c.path, c.line), sel: null }) })) };
    }
    const def = det.def;
    const nm = def ? def.qname || name : name;
    const counts = det.impactCounts;
    const ready = det.state === 'ready';
    const risk = det.impact ? det.impact.risk : { level: 'unknown', atLeast: false };
    const total = (r) => (r ? r.total : null);
    const stats = {
      callers: focusNode && data.callers ? data.callers.total : ready ? det.callerTotal : null,
      calls: focusNode && data.callees ? data.callees.total : ready ? det.calleeTotal : null,
      tests: ready && det.tests ? total(det.tests) : null,
    };
    const summary = det.state === 'loading' ? { state: 'loading' }
      : ready && counts ? { state: 'ready', direct: counts.direct, indirect: counts.indirect, dispatch: counts.dispatch, atLeast: !!(det.impact && (det.impact.truncated || risk.atLeast) && false), tests: ready && det.tests ? total(det.tests) : null, riskLevel: risk.level, riskAtLeast: risk.atLeast }
        : { state: 'unavailable' };
    const hrefs = {
      open: hrefSymbol(ctx, nm), pack: ctx.href('/pack', { task: nm }), callers: ctx.href(['symbol', nm], { tab: 'callers' }), tables: ctx.href(['symbol', nm], { tab: 'tables' }),
      tests: ctx.href(['symbol', nm], { tab: 'tests' }), plan: ctx.href(['refactor', 'rename'], { name: nm }), owners: ctx.href('/people'),
    };
    const extra = [];
    if (focusNode && data.callees && data.callees.notes && data.callees.notes[0]) extra.push(data.callees.notes[0]);
    const unseen = det.state === 'loading' ? { state: 'loading' } : unseenOf(det.impact, extra);
    const follow = focusNode ? null : { label: 'Follow this function', onClick: () => set({ focus: formatRef(nm, def && def.path, def && def.line), sel: null, to: null }) };
    return {
      badge: kindBadge(nm, def && def.path), word: kindBadge(nm, def && def.path) === 'T' ? 'test' : 'function', name: nm,
      sub: def ? `${def.path}:${def.line}` : det.state === 'loading' ? '' : 'Not found in the index', summary, stats, link, hrefs, owners: det.owners ? { state: 'ready', people: det.owners.people.map((p) => p.name) } : { state: det.state === 'loading' ? 'loading' : 'unavailable', people: [] },
      unseen, follow,
    };
  }

  function relationsOf(path) {
    const edges = data.structure.edges.filter((e) => e.from !== e.to && e.calls > 0);
    return { out: new Set(edges.filter((e) => e.from === path).map((e) => e.to)).size, in: new Set(edges.filter((e) => e.to === path).map((e) => e.from)).size };
  }

  function folderLinkModel(edge) {
    const e = edge.data || edge;
    const fromName = e.fromLabel || baseOf(e.from) || e.from; const toName = e.toLabel || baseOf(e.to) || e.to;
    const both = (p) => p && !p.startsWith('__');
    return {
      data: e, fromName, toName,
      hrefs: { from: both(e.from) ? ctx.href('/graph', { lens: q.lens, focus: e.from }) : '', to: both(e.to) ? ctx.href('/graph', { lens: q.lens, focus: e.to }) : '' },
      explore: [
        { label: `Folder ${fromName}`, onClick: () => set({ sel: e.from }) },
        { label: `Folder ${toName}`, onClick: () => set({ sel: e.to }) },
        { label: 'See them in the folder list', href: ctx.href('/folders', { focus: q.focus }) },
      ],
    };
  }

  function renderInspector() {
    inspecting = '';
    let node;
    if (!data || data.kind !== 'ok' || !scene) {
      node = quietInspector(!data ? 'Details appear here once the graph has loaded.' : data.kind === 'na' ? 'This lens needs a tool this server does not have yet, so there is nothing to select.' : data.kind === 'trace-form' ? 'Details appear here once a path has been traced.' : 'Choose a function to see its details here.');
      mount(side, node); return;
    }
    const sel = selectionNow();
    const f = data.focus;
    if (SYMBOL_LENS.has(q.lens)) {
      if (sel && sel.type === 'edge' && q.lens === 'trace') {
        const e = sel.edge; const [from, to] = e.id.split('>');
        node = hopInspector({
          from, to, evidence: e.evidence,
          hrefs: { from: hrefSymbol(ctx, from), to: hrefSymbol(ctx, to) },
          link: { from, to, tier: e.tier, why: e.evidence && e.evidence.why, count: 1, evidence: e.evidence ? { path: e.evidence.path, line: e.evidence.line, label: `${baseOf(e.evidence.path)}:${e.evidence.line}`, href: hrefSymbol(ctx, from) } : null },
          explore: [{ label: `Select ${from}`, onClick: () => set({ sel: from }) }, { label: `Select ${to}`, onClick: () => set({ sel: to }) }],
          unseen: unseenOf(data.trace),
        });
        mount(side, node); return;
      }
      let target = null;
      if (sel && sel.type === 'node') target = sel.node;
      else if (sel && sel.type === 'loose') target = { id: sel.id, label: parseRef(sel.id).name, ref: parseRef(sel.id), loose: true };
      const isFocus = !target || target.id === f.id;
      const ref = isFocus ? f.args : target.ref || parseRef(target.id);
      const m = fnModel(ref, isFocus ? f.name : target.label, isFocus ? kindBadge(f.name, f.path) : target.badge, isFocus ? null : fnLink(target, f), isFocus);
      node = m.ambiguous ? candidatesInspector(m) : fnInspector(m);
      mount(side, node); return;
    }
    // folder lenses
    const folders = data.structure.folders;
    if (sel && sel.type === 'edge') {
      node = folderLinkInspector(folderLinkModel(sel.edge));
    } else if (sel && sel.type === 'node' && sel.node.outsideData) {
      node = outsideInspector(outsideModel(sel.node.outsideData));
    } else if (sel && sel.type === 'node' && sel.node.data && sel.node.data.callsOut !== undefined) {
      node = folderInspector(folderModel(sel.node.data));
    } else if (sel && sel.type === 'node' && sel.node.shape === 'cell') {
      node = folderLinkInspector(folderLinkModel({ data: sel.node.data }));
    } else if (sel && sel.type === 'loose') {
      const fo = folders.find((x) => x.path === sel.id);
      node = fo ? folderInspector(folderModel(fo)) : quietInspector(`${sel.id} is not drawn in this view.`);
    } else {
      node = scopeInspector(scopeModel());
    }
    mount(side, node);
  }

  function outsideModel(o) {
    return {
      data: o, scope: q.focus ? baseOf(q.focus) : 'this project',
      hrefs: { inside: ctx.href('/graph', { lens: q.lens, focus: o.path }), open: ctx.href('/folders', { focus: o.path }) },
      explore: [{ label: 'See it in the folder list', href: ctx.href('/folders', { focus: o.path }) }, { label: 'Plan a safe change', href: ctx.href(['refactor', 'move']) }, { label: 'Who owns it', href: ctx.href('/people') }],
    };
  }
  function structureUnseen() {
    const notes = (data && data.structure && data.structure.notes) || [];
    const calls = notes.find((n) => /calls_out and calls_in/.test(n));
    const tested = notes.find((n) => /tested_pct/.test(n));
    const conf = notes.find((n) => /medium or low confidence/.test(n));
    const list = [calls, tested, conf].filter(Boolean);
    return list.length ? { lead: list[0], more: list.slice(1) } : { lead: 'Folder totals count the calls the index could bind. Calls into libraries and generated code are not included.', more: [] };
  }
  function folderModel(f) {
    return {
      data: f, relations: relationsOf(f.path), link: null, unseen: structureUnseen(),
      hrefs: {
        open: ctx.href('/folders', { focus: f.path }), pack: ctx.href('/pack', { task: f.path }), inside: ctx.href('/graph', { lens: q.lens === 'matrix' || q.lens === 'risk' ? q.lens : 'folders', focus: f.path }),
        list: ctx.href('/folders', { focus: f.path }), plan: ctx.href(['refactor', 'move']), owners: ctx.href('/people'),
      },
    };
  }
  function scopeModel() {
    const fs = data.structure.folders;
    const sum = (k) => fs.reduce((t, x) => t + x[k], 0);
    const name = q.focus || rootName || 'This project';
    // "Files here" (the files directly in this folder) is drawn as a box but is not a folder: every count of folders on this
    // screen leaves it out, so the inspector, the insight and the table agree (g2 F15)
    const inner = fs.filter((x) => !x.self).length;
    return {
      name, sub: `${plural(inner, 'folder')} inside`,
      hrefs: { open: ctx.href('/folders', { focus: q.focus }), pack: ctx.href('/pack', q.focus ? { task: q.focus } : {}) },
      sentence: [q.focus ? 'This folder holds ' : 'This project holds ', h('b', null, plural(sum('symbols'), 'symbol')), ' in ', h('b', null, plural(sum('files'), 'file')), ', spread over ', h('b', null, plural(inner, 'folder')), '. ',
        `${number(fs.filter((x) => !x.self && x.risk === 'high').length)} of them are High risk.`],
      figs: [[sum('files'), 'Files'], [sum('callsOut'), 'Calls out'], [inner, 'Folders']],
      explore: [{ label: 'Open the folder list', href: ctx.href('/folders', { focus: q.focus }) }, ...(q.focus ? [{ label: 'Go up one level', onClick: () => up() }] : [])],
      unseen: 'Totals add up the folders drawn here. Calls into libraries and generated code are not counted.',
    };
  }

  // ---- scope bar and controls ------------------------------------------------------------------------------------------
  function scopeFolder() { return SYMBOL_LENS.has(q.lens) ? (data && data.focus ? dirOf(data.focus.path) : null) : q.focus; }
  function renderScope() {
    const folder = scopeFolder();
    const lens = SYMBOL_LENS.has(q.lens) ? 'folders' : q.lens;
    const rootLabel = rootName || 'This project';
    const path = [];
    if (folder === null || folder === '') path.push({ label: rootLabel });
    else {
      path.push({ label: rootLabel, href: formatHash('/graph', { lens }) }); // the whole project: no folder, no scope
      ancestorsOf(folder).forEach((a, i, all) => path.push(i === all.length - 1 ? { label: a.label } : { label: a.label, href: ctx.href('/graph', { lens, focus: a.path }) }));
    }
    // the chosen scope, when the bar shows another folder: function lenses start in it and follow calls wherever they go
    const note = q.scope && folder !== q.scope ? (SYMBOL_LENS.has(q.lens) ? `Scope: ${q.scope}. Functions start there; calls are followed wherever they go.` : `Scope: ${q.scope}`) : undefined;
    mount(scopeEl, ScopeBar({ path, note, sibling: siblings.root, action: { label: 'Open folder list', href: ctx.href('/folders', folder ? { focus: folder } : {}) } }));
  }
  function syncControls() {
    lensSeg.setSelected(q.lens);
    tableBtn.setAttribute('aria-pressed', String(q.view === 'table'));
    tableBtn.classList.toggle('on', q.view === 'table');
    certainty.refresh(); certainty.relabel(); links.refresh();
  }

  // ---- keyboard ----------------------------------------------------------------------------------------------------------
  const isEditable = (t) => !!t && (t.isContentEditable || /^(INPUT|TEXTAREA|SELECT)$/.test(t.tagName));
  function onKey(e) {
    const app = document.getElementById('app');
    if (app && app.inert) return;
    if (e.defaultPrevented || e.metaKey || e.ctrlKey || e.altKey || isEditable(e.target)) return;
    if (e.target && e.target.closest && e.target.closest('[role="menu"]')) return;
    const k = e.key;
    if (/^[1-6]$/.test(k)) { e.preventDefault(); switchLens(LENSES[Number(k) - 1].id); return; }
    if (k === 'f' || k === 'F') { e.preventDefault(); canvas.fit(); return; }
    if (k === '+' || k === '=') { e.preventDefault(); canvas.zoomIn(); return; }
    if (k === '-' || k === '_') { e.preventDefault(); canvas.zoomOut(); return; }
    if (k === 'Escape') { if (live().sel) { e.preventDefault(); set({ sel: null }); } return; }
    if (k === 'Backspace') { e.preventDefault(); up(); }
  }
  document.addEventListener('keydown', onKey);

  // ---- update and teardown --------------------------------------------------------------------------------------------------
  function update(next) {
    ctx = next;
    const prev = q;
    q = readQuery(ctx);
    if (q.lens !== prev.lens || q.focus !== prev.focus || q.to !== prev.to) { expand.left = 0; expand.right = 0; expand.rings = {}; expand.folders = 0; twinShown.clear(); }
    syncControls();
    syncTraceForm();
    if (main !== 'done' || dataKey(q) !== dataKey(prev)) { loadMain(); renderScope(); return; }
    if (q.links !== prev.links) { present(true); return; }
    if (q.view !== prev.view) { applyView(); if (q.view === 'table') renderTwin(); else canvas.fit(); }
    if (q.sel !== prev.sel) { paintSelection(); renderTwin(); renderInspector(); }
    else renderInspector();
    renderTrail();
  }
  function destroy() {
    gen += 1;
    clearTimeout(skeletonTimer);
    document.removeEventListener('keydown', onKey);
    canvas.destroy();
  }

  syncControls();
  renderScope();
  renderLegend();
  mount(side, quietInspector('Details appear here once the graph has loaded.'));
  loadMain();
  return { el: root, update, destroy, title: 'Graph' };
}
