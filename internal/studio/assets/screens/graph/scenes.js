// Scenes: what the canvas draws for each lens, built from tool answers. Pure data in, plain objects out (no DOM), unit tested.
//
// scene = {
//   lens, nodes, edges, decor, bounds, insight,
//   table: { groups: [{ caption, columns, rows, rowKey }] },       the same facts as a real table (the "twin")
//   note: string,                                                  honest limits ("Drawing the 60 largest of 212 folders")
// }
// node  = { key, id, shape, x, y, w, h, label, sub, badge, tier, aria, title, open, more }
//   key is unique in the scene, id is what `sel` carries (two boxes may show the same function), open says what a double-click does.
// edge  = { id, from, to, d, mx, my, tier, width, pill, aria, calls }
import {
  BOX, FOCUS, MAX_NODES, boundsOf, capList, chainsLayout, columnsLayout, edgeBetween, gridLayout, layeredLayout, lineWidth, ringsLayout, treemap,
} from './layout.js';
import { TIERS, baseOf, dominantTier, groupRows, isTestPath, outsideTraffic, riskWord, shortLocation, tierOf, weakest } from './parse.js';

export const TIER_WORD = { exact: 'Exact', high: 'High', medium: 'Medium', low: 'Low' };
const STEP_WORD = { 2: 'TWO', 3: 'THREE', 4: 'FOUR', 5: 'FIVE', 6: 'SIX' };

const plural = (n, one, many) => (n === 1 ? `${fmt(n)} ${one}` : `${fmt(n)} ${many || one + 's'}`);
const fmt = (n) => new Intl.NumberFormat('en-US').format(n);

/** 'fn' for a function, 'T' for a test. */
export function kindBadge(name, path) { return isTestPath(path) || /^Test[A-Z_]/.test(String(name)) ? 'T' : 'fn'; }

/** Ids that stay unique when two boxes carry the same name: the second gets name@path:line. */
function uniqueIds(groups) {
  const seen = new Map();
  for (const g of groups) seen.set(g.name, (seen.get(g.name) || 0) + 1);
  return groups.map((g) => (seen.get(g.name) > 1 && g.path ? `${g.name}@${g.path}${g.line ? ':' + g.line : ''}` : g.name));
}

function sortGroups(groups) {
  const rank = { exact: 0, high: 1, medium: 2, low: 3 };
  return [...groups].sort((a, b) => Number(a.isTest) - Number(b.isTest) || rank[a.tier] - rank[b.tier] || a.name.localeCompare(b.name));
}

/** Link kinds a lens can filter. `links` is null (everything) or a Set of the kinds to show. */
export const LINK_KINDS = {
  functions: [{ id: 'callers', label: 'Callers' }, { id: 'calls', label: 'Calls' }, { id: 'tests', label: 'Tests' }],
  impact: [{ id: 'direct', label: 'Direct' }, { id: 'indirect', label: 'Indirect' }, { id: 'dispatch', label: 'Through an interface' }],
};

// ---- Functions ----------------------------------------------------------------------------------

/**
 * @param {{focus: {id: string, name: string, path?: string, line?: number}, callers: any, callees: any}} d
 *   callers / callees: results of readRelation (rows, total, complete)
 * @param {{expandLeft?: number, expandRight?: number, links?: Set<string>|null}} v
 */
export function buildFunctionsScene(d, v = {}) {
  const links = v.links || null;
  const on = (k) => !links || links.has(k);
  const mk = (rows) => groupRows(rows).map((g) => ({ ...g, isTest: kindBadge(g.name, g.path) === 'T' }));
  let callerGroups = sortGroups(mk(d.callers.rows)).filter((g) => (g.isTest ? on('tests') : on('callers')));
  let calleeGroups = on('calls') ? sortGroups(mk(d.callees.rows)) : [];
  const side = Math.floor((MAX_NODES - 3) / 2); // never more than MAX_NODES boxes, however far the lists were expanded
  const showL = Math.min(v.expandLeft || 6, side); const showR = Math.min(v.expandRight || 6, side);
  const capL = capList(callerGroups, showL); const capR = capList(calleeGroups, showR);
  const lIds = uniqueIds(capL.visible); const rIds = uniqueIds(capR.visible);
  const unloadedL = Math.max(0, d.callers.total - d.callers.rows.length);
  const unloadedR = Math.max(0, d.callees.total - d.callees.rows.length);
  const moreL = capL.hidden + (on('callers') ? unloadedL : 0);
  const moreR = capR.hidden + (on('calls') ? unloadedR : 0);

  const leftItems = capL.visible.map((g, i) => ({ g, id: lIds[i], side: 'L' }));
  if (moreL > 0) leftItems.push({ more: true, side: 'L', count: moreL });
  const rightItems = capR.visible.map((g, i) => ({ g, id: rIds[i], side: 'R' }));
  if (moreR > 0) rightItems.push({ more: true, side: 'R', count: moreR });
  const pitch = Math.max(52, Math.min(72, 760 / Math.max(leftItems.length, rightItems.length, 1)));
  const lay = columnsLayout(leftItems, rightItems, { pitch });

  const f = d.focus;
  const focusNode = {
    key: 'focus', id: f.id, shape: 'focus', ...lay.focus, label: f.name, sub: f.path ? shortLocation(f.path, f.line) + ' · focus' : 'focus', badge: kindBadge(f.name, f.path),
    aria: `Function ${f.name}, the one this graph is about`, open: { type: 'symbol', name: f.id },
  };
  const nodes = [focusNode];
  const edges = [];
  const place = (it, p) => {
    if (it.more) {
      nodes.push({
        key: `more-${it.side}`, id: `more-${it.side}`, shape: 'more', x: p.x, y: p.y + 5, w: p.w, h: 34,
        label: `+ ${fmt(it.count)} more ${it.side === 'L' ? 'callers' : 'called functions'}`, aria: `Show ${fmt(it.count)} more ${it.side === 'L' ? 'callers' : 'called functions'}`,
        open: { type: 'expand', side: it.side }, noSelect: true,
      });
      return;
    }
    const g = it.g;
    const first = g.sites[0];
    const calls = g.sites.length;
    const key = `${it.side}:${it.id}`;
    nodes.push({
      key, id: it.id, shape: 'box', x: p.x, y: p.y, w: p.w, h: p.h, label: g.name, badge: g.isTest ? 'T' : 'fn', tier: g.tier,
      sub: shortLocation(first.path, first.line) + (calls > 1 ? ` · ${fmt(calls)} calls` : ''),
      title: `${g.name}\n${first.path}:${first.line}`,
      aria: `${g.isTest ? 'Test' : 'Function'} ${g.name}, ${it.side === 'L' ? 'calls' : 'called by'} ${f.name}, ${TIER_WORD[g.tier]}${calls > 1 ? `, ${fmt(calls)} call sites` : ''}`,
      open: { type: 'symbol', name: g.name },
      ref: { name: g.name, path: it.side === 'L' ? first.path : '', line: 0 }, evidence: { path: first.path, line: first.line, why: g.why, source: g.source, sites: calls },
    });
    const a = it.side === 'L' ? p : lay.focus; const b = it.side === 'L' ? lay.focus : p;
    const e = edgeBetween(a, b);
    edges.push({
      id: it.side === 'L' ? `${it.id}>${f.id}` : `${f.id}>${it.id}`, from: it.side === 'L' ? key : 'focus', to: it.side === 'L' ? 'focus' : key, ...e,
      other: it.id, tier: g.tier, width: 1.8, calls, selPill: `${TIER_WORD[g.tier].toLowerCase()} · line ${first.line}`, aria: `${it.side === 'L' ? g.name : f.name} calls ${it.side === 'L' ? f.name : g.name}, ${TIER_WORD[g.tier]}`,
    });
  };
  lay.left.forEach((p, i) => place(leftItems[i], p));
  lay.right.forEach((p, i) => place(rightItems[i], p));

  const distinctL = callerGroups.length; const distinctR = calleeGroups.length;
  const lTotal = on('callers') || on('tests') ? d.callers.total : 0;
  const decor = [];
  const hdrL = lTotal === distinctL || !d.callers.complete ? fmt(lTotal) : `${fmt(distinctL)} functions · ${fmt(lTotal)} calls`;
  decor.push({ t: 'text', x: lay.headers.left.x, y: lay.headers.left.y, cls: 'gx-hdr', text: `CALLED BY · ${hdrL}` });
  const rTotal = on('calls') ? d.callees.total : 0;
  const hdrR = rTotal === distinctR || !d.callees.complete ? fmt(rTotal) : `${fmt(distinctR)} functions · ${fmt(rTotal)} calls`;
  decor.push({ t: 'text', x: lay.headers.right.x, y: lay.headers.right.y, cls: 'gx-hdr', text: `CALLS · ${hdrR}` });
  const bounds = boundsOf([...nodes, ...decor.map((x) => ({ x: x.x, y: x.y - 14, w: 0, h: 14 }))]);

  const rowsFor = (side, list) => list.flatMap((g) => g.sites.map((s) => ({ g, s, side })));
  const tableRows = [
    ...rowsFor('L', callerGroups).map(({ g, s }) => ({ id: `${g.name}>${f.id}`, from: g.name, fromHref: g.name, to: f.name, toHref: f.id, where: shortLocation(s.path, s.line), whereTitle: `${s.path}:${s.line}`, tier: s.tier, kind: g.isTest ? 'Test' : 'Call', selId: g.name })),
    ...rowsFor('R', calleeGroups).map(({ g, s }) => ({ id: `${f.id}>${g.name}`, from: f.name, fromHref: f.id, to: g.name, toHref: g.name, where: shortLocation(s.path, s.line), whereTitle: `${s.path}:${s.line}`, tier: s.tier, kind: 'Call', selId: g.name })),
  ];
  return {
    lens: 'functions', nodes, edges, decor, bounds,
    insight: `${f.name} is called by ${plural(lTotal, 'thing')} and calls ${fmt(on('calls') ? d.callees.total : 0)}. Click a box to see its details, double-click it to open its full page.`,
    note: moreL + moreR > 0 && nodes.length >= MAX_NODES ? `Drawing ${fmt(nodes.length)} boxes. The table lists every link.` : '',
    table: { groups: [{ caption: `Links of ${f.name}: who calls it and what it calls`, columns: linkColumns(), rows: tableRows, rowKey: (r) => r.id + '|' + r.where }] },
    counts: { callers: d.callers.total, calls: d.callees.total, shownL: capL.visible.length, shownR: capR.visible.length },
  };
}

function linkColumns() {
  return [
    { key: 'from', label: 'From', type: 'link', mono: true },
    { key: 'to', label: 'To', type: 'link', mono: true },
    { key: 'where', label: 'Where', type: 'where', mono: true },
    { key: 'tier', label: 'How sure', type: 'tier' },
  ];
}

// ---- Impact -------------------------------------------------------------------------------------

/**
 * @param {{focus: {id: string, name: string}, impact: any}} d impact = readImpact result
 * @param {{expand?: Record<number, number>, links?: Set<string>|null}} v expand: ring index -> how many dots to draw
 */
/**
 * The headline of the Impact lens. The figures are the tool's own totals (its summary), not the rows one page carried, and
 * direct and indirect are told apart; when the rings draw fewer than that, the sentence says how many (g2 F04).
 */
export function impactInsight(imp, loadedAffected) {
  // the rows are the whole answer when the page is complete; otherwise the summary's totals are the truth
  const c = !imp.complete && imp.counts ? imp.counts : null;
  const direct = c ? c.direct : imp.direct.length;
  const indirect = c ? c.indirect : imp.indirect.length;
  const dispatch = c ? c.dispatch : imp.dispatch.length;
  const total = direct + indirect;
  const parts = [`${plural(total, 'function')} could be affected by a change here: ${fmt(direct)} ${direct === 1 ? 'calls' : 'call'} it directly and ${fmt(indirect)} ${indirect === 1 ? 'reaches' : 'reach'} it through other calls`];
  if (dispatch) parts.push(`, and ${fmt(dispatch)} more ${dispatch === 1 ? 'is' : 'are'} reached through an interface`);
  parts.push('.');
  const loaded = loadedAffected + imp.dispatch.length;
  if (loaded < total + dispatch) parts.push(` The rings show the first ${fmt(loaded)}; pick “+ more” or the table for the rest.`);
  else if (imp.truncated) parts.push(' The list may be incomplete.');
  parts.push(' Closer rings are hit sooner.');
  return parts.join('');
}

export function buildImpactScene(d, v = {}) {
  const links = v.links || null;
  const on = (k) => !links || links.has(k);
  const imp = d.impact;
  const byDepth = new Map();
  if (on('direct')) byDepth.set(1, imp.direct);
  if (on('indirect')) for (const r of imp.indirect) { const k = Math.max(2, r.depth || 2); if (!byDepth.has(k)) byDepth.set(k, []); byDepth.get(k).push(r); }
  const depths = [...byDepth.keys()].sort((a, b) => a - b);
  const ringDefs = depths.map((k) => ({
    id: `d${k}`, items: byDepth.get(k), label: k === 1 ? 'DIRECT' : `${STEP_WORD[k] || k} STEPS AWAY`, depth: k,
  }));
  if (on('dispatch') && imp.dispatch.length) ringDefs.push({ id: 'dispatch', items: imp.dispatch, label: 'THROUGH AN INTERFACE', depth: 0 });

  const seen = new Set();
  const rings = ringDefs.map((rd, ri) => {
    const cap = Math.min(v.expand && v.expand[ri] ? v.expand[ri] : 36, MAX_NODES);
    const items = rd.items.filter((r) => { const k = r.name + '@' + r.path + ':' + r.line + rd.id; if (seen.has(k)) return false; seen.add(k); return true; });
    const { visible, hidden } = capList(items, cap);
    const list = visible.map((r) => ({ r }));
    // the direct ring knows its true size from the tool's summary when only a page was read: the "+N" counts the rest too
    const known = rd.depth === 1 && !imp.complete && imp.counts ? Math.max(imp.counts.direct, items.length) : items.length;
    const more = hidden + (known - items.length);
    if (more > 0) list.push({ more: true, count: more, ring: ri });
    return { rd, list, total: known };
  });
  const lay = ringsLayout(rings.map((x) => x.list), { minGap: 28 });
  const nodes = [];
  const ids = uniqueIds(rings.flatMap((x) => x.list.filter((i) => !i.more).map((i) => ({ name: i.r.name, path: i.r.path, line: i.r.line }))));
  let idx = 0;
  const decor = [];
  const f = d.focus;
  nodes.push({ key: 'focus', id: f.id, shape: 'centre', x: -44, y: -44, w: 88, h: 88, label: shortName(f.name), aria: `Function ${f.name}, the one a change would start from`, open: { type: 'symbol', name: f.id }, title: f.name });
  // the biggest ring is drawn first so the smaller ones stay visible on top of it
  for (let ri = lay.radii.length - 1; ri >= 0; ri--) decor.push({ t: 'circle', cx: 0, cy: 0, r: lay.radii[ri], cls: ri === 0 ? 'gx-ring first' : 'gx-ring' });
  // the label sits clear of the ring, so a "+N" pill drawn on the ring at the top never covers it (g2 F18)
  lay.radii.forEach((radius, ri) => decor.push({ t: 'text', x: 0, y: -radius - 24, cls: 'gx-ring-l', anchor: 'middle', text: `${rings[ri].rd.label} · ${fmt(rings[ri].total)}` }));
  lay.rings.forEach((placed, ri) => {
    const rd = rings[ri].rd;
    placed.forEach((p) => {
      if (p.more) {
        nodes.push({ key: `more-${ri}`, id: `more-${ri}`, shape: 'more-dot', x: p.x - 36, y: p.y - 14, w: 72, h: 28, label: `+${fmt(p.count)}`, aria: `Show ${fmt(p.count)} more in ${rd.label.toLowerCase()}`, open: { type: 'expand', ring: ri }, noSelect: true });
        return;
      }
      const id = ids[idx++];
      const r = p.r;
      const dispatch = rd.id === 'dispatch';
      nodes.push({
        key: `i:${id}:${ri}`, id, shape: 'dot', x: p.x - 8, y: p.y - 8, w: 16, h: 16, cx: p.x, cy: p.y, angle: p.angle, label: r.name, tier: dispatch ? 'low' : r.tier, dashed: dispatch,
        sub: shortLocation(r.path, r.line), title: `${r.name}\n${r.path}`,
        aria: `${dispatch ? 'Reached through an interface' : rd.depth === 1 ? 'Calls it directly' : `${rd.depth} calls away`}: ${r.name}, ${TIER_WORD[r.tier]}`,
        ref: { name: r.name, path: r.path, line: 0 }, open: { type: 'symbol', name: r.name }, linkKind: r.kind, evidence: { path: r.path, line: r.line, why: r.why, source: '', sites: 1 },
      });
    });
  });
  const affected = imp.direct.length + imp.indirect.length;
  const tableRows = [...imp.direct, ...imp.indirect, ...imp.dispatch].map((r) => ({
    id: r.name + '@' + r.path, name: r.name, nameHref: r.name, reach: r.kind === 'direct' ? 'Calls it directly' : r.kind === 'dispatch' ? 'Through an interface' : `${r.depth} calls away`,
    where: shortLocation(r.path, r.line || 0), whereTitle: r.path, tier: r.tier, selId: r.name,
  }));
  return {
    lens: 'impact', nodes, edges: [], decor, bounds: lay.bounds,
    insight: impactInsight(imp, affected),
    table: {
      groups: [{
        caption: `Everything a change to ${f.name} could reach`,
        columns: [{ key: 'name', label: 'Function', type: 'link', mono: true }, { key: 'reach', label: 'Reach' }, { key: 'where', label: 'Where', type: 'where', mono: true }, { key: 'tier', label: 'How sure', type: 'tier' }],
        rows: tableRows, rowKey: (r) => r.id,
      }],
    },
    counts: { direct: imp.direct.length, indirect: imp.indirect.length, dispatch: imp.dispatch.length },
  };
}

function shortName(name) { const s = String(name); const i = s.lastIndexOf('.'); const t = i >= 0 ? s.slice(i + 1) : s; return t.length > 11 ? t.slice(0, 10) + '…' : t; }

// ---- Trace --------------------------------------------------------------------------------------

/**
 * @param {{from: {id: string}, to: {id: string}, trace: any}} d trace = readTrace result
 */
export function buildTraceScene(d, v = {}) {
  const tr = d.trace;
  const routes = (v.firstOnly ? tr.routes.slice(0, 1) : tr.routes).slice(0, 6);
  const idsByRoute = routes.map((rt) => [rt.hops[0].from, ...rt.hops.map((h) => h.to)]);
  const lay = chainsLayout(idsByRoute, { top: 36 });
  const nodes = []; const edges = []; const decor = [];
  const locOf = new Map();
  tr.routes.forEach((rt) => rt.hops.forEach((h) => { if (!locOf.has(h.from)) locOf.set(h.from, h); }));
  const endLoc = (name, ri, step) => {
    if (tr.from && name === tr.from.name && step === 0) return `${baseOf(tr.from.path)}:${tr.from.line}`;
    if (tr.to && name === tr.to.name && step === idsByRoute[ri].length - 1) return `${baseOf(tr.to.path)}:${tr.to.line}`;
    const h = routes[ri].hops[step];
    return h ? shortLocation(h.path, 0) : '';
  };
  // The call site of a hop is written inside the function the hop leaves, so its file is where that function is defined.
  const traceRef = (name, ri, step) => {
    const hops = routes[ri].hops;
    const last = step === idsByRoute[ri].length - 1;
    if (!last) return { name, path: hops[step].path, line: step === 0 && tr.from && tr.from.name === name ? tr.from.line : 0 };
    return tr.to && tr.to.name === name ? { name, path: tr.to.path, line: tr.to.line } : { name, path: '', line: 0 };
  };
  const laneTop = (ri) => 36 + ri * (68 + 72);
  routes.forEach((rt, ri) => {
    decor.push({ t: 'text', x: 0, y: laneTop(ri) - 14, cls: 'gx-hdr', text: `${ri === 0 ? 'SHORTEST PATH' : 'ANOTHER PATH'} · ${fmt(rt.hops.length)} ${rt.hops.length === 1 ? 'HOP' : 'HOPS'}` });
  });
  lay.nodes.forEach((p) => {
    const name = idsByRoute[p.lane][p.step];
    nodes.push({
      key: `t${p.lane}:${p.step}`, id: name, shape: 'hop', x: p.x, y: p.y, w: p.w, h: p.h, label: name, sub: endLoc(name, p.lane, p.step), tier: undefined,
      title: name, aria: `Step ${p.step + 1} of ${fmt(idsByRoute[p.lane].length)} on route ${p.lane + 1}: ${name}`, open: { type: 'symbol', name },
      ref: traceRef(name, p.lane, p.step), primary: p.lane === 0, focusEnd: p.step === 0 || p.step === idsByRoute[p.lane].length - 1,
    });
  });
  routes.forEach((rt, ri) => {
    rt.hops.forEach((hop, i) => {
      const a = lay.nodes.find((n) => n.lane === ri && n.step === i); const b = lay.nodes.find((n) => n.lane === ri && n.step === i + 1);
      const y = a.y + a.h / 2;
      edges.push({
        id: `${hop.from}>${hop.to}`, from: `t${ri}:${i}`, to: `t${ri}:${i + 1}`, d: `M${a.x + a.w} ${y} H${b.x}`, mx: (a.x + a.w + b.x) / 2, my: y - 8,
        tier: hop.tier, width: 2.4, label: TIER_WORD[hop.tier].toLowerCase(), aria: `${hop.from} calls ${hop.to}, ${TIER_WORD[hop.tier]}`, calls: 1,
        evidence: { path: hop.path, line: hop.line, why: hop.why, source: hop.source }, soft: ri > 0,
      });
    });
  });
  const tableRows = routes.flatMap((rt, ri) => rt.hops.map((h, i) => ({
    id: `${ri}:${i}`, route: `Route ${ri + 1}`, hop: i + 1, from: h.from, fromHref: h.from, to: h.to, toHref: h.to, where: shortLocation(h.path, h.line), whereTitle: `${h.path}:${h.line}`, tier: h.tier, selId: `${h.from}>${h.to}`,
  })));
  const first = routes[0];
  return {
    lens: 'trace', nodes, edges, decor, bounds: lay.bounds ? { ...lay.bounds, y: 0, h: lay.bounds.h + 36 } : { x: 0, y: 0, w: 1, h: 1 },
    insight: first
      ? `The shortest way from ${d.from.name} to ${d.to.name} is ${plural(first.hops.length, 'hop')}, and its weakest hop is ${TIER_WORD[first.hops.reduce((t, h) => weakest(t, h.tier), 'exact')].toLowerCase()}.${routes.length > 1 ? ` ${fmt(routes.length - 1)} other ${routes.length === 2 ? 'path is' : 'paths are'} the same length.` : ''}`
      : '',
    table: {
      groups: [{
        caption: `How ${d.from.name} reaches ${d.to.name}, hop by hop`,
        columns: [{ key: 'route', label: 'Route' }, { key: 'hop', label: 'Hop', align: 'right' }, { key: 'from', label: 'From', type: 'link', mono: true }, { key: 'to', label: 'To', type: 'link', mono: true }, { key: 'where', label: 'Where', type: 'where', mono: true }, { key: 'tier', label: 'How sure', type: 'tier' }],
        rows: tableRows, rowKey: (r) => r.id,
      }],
    },
    counts: { routes: tr.routes.length, hops: first ? first.hops.length : 0 },
  };
}

// ---- Folders ------------------------------------------------------------------------------------

export const FOLDER_BOX = { w: 192, h: 84 };
export const OUTSIDE_MAX = 10;

function linkFilter(edges, links) {
  if (!links || links === 'all') return edges;
  const n = links === 'top10' ? 10 : links === 'top25' ? 25 : edges.length;
  return [...edges].sort((a, b) => b.calls - a.calls).slice(0, n);
}

/** Fold the folders past the limit into one "+N more" entry. */
function capFolders(folders, limit) {
  const sorted = [...folders].sort((a, b) => b.symbols - a.symbols || a.path.localeCompare(b.path));
  const { visible, hidden } = capList(sorted, Math.min(limit, MAX_NODES - 1 - OUTSIDE_MAX));
  return { visible, hidden: sorted.slice(visible.length), hiddenCount: hidden };
}

/** What a folder box is called: a folder holding files directly in the scope is "Files here". */
export const folderLabel = (f) => (f.self ? 'Files here' : f.name);
const langLine = (f) => [f.lang, `${fmt(f.symbols)} symbols`].filter(Boolean).join(' · ');
const moreWord = (n) => `+ ${fmt(n)} more ${n === 1 ? 'folder' : 'folders'}`;

/**
 * The folders inside `focus`, and the folders outside it that they talk to (drawn dashed, as "outside").
 * @param {{focus: string, structure: any}} d structure = readStructure result for `focus`
 * @param {{expand?: number, links?: string}} v
 */
export function buildFoldersScene(d, v = {}) {
  const s = d.structure;
  const { visible, hidden, hiddenCount } = capFolders(s.folders, v.expand || 60);
  const listed = new Set(s.folders.map((f) => f.path));
  const vis = new Set(visible.map((f) => f.path));
  const outside = outsideTraffic(s.edges.filter((e) => vis.has(e.from) || vis.has(e.to)), listed).slice(0, OUTSIDE_MAX);
  const out = new Set(outside.map((o) => o.path));
  const known = (p) => vis.has(p) || out.has(p);
  const allEdges = s.edges.filter((e) => known(e.from) && known(e.to) && e.from !== e.to && e.calls > 0 && (vis.has(e.from) || vis.has(e.to)));
  const edgesIn = linkFilter(allEdges, v.links);
  const maxCalls = Math.max(1, ...edgesIn.map((e) => e.calls));
  const nodesIn = [...visible.map((f) => ({ id: f.path, w: FOLDER_BOX.w, h: FOLDER_BOX.h })), ...outside.map((o) => ({ id: o.path, w: FOLDER_BOX.w, h: FOLDER_BOX.h - 8 }))];
  const lay = layeredLayout(nodesIn, edgesIn.map((e) => ({ from: e.from, to: e.to, weight: e.calls })), { gapX: 84, gapY: 32 });
  const nodes = []; const edges = []; const decor = [];
  const scopeName = d.focus ? baseOf(d.focus) : 'this project';
  for (const f of visible) {
    const p = lay.positions.get(f.path);
    nodes.push({
      key: 'f:' + f.path, id: f.path, shape: 'folder', x: p.x, y: p.y, w: p.w, h: p.h, label: folderLabel(f), sub: langLine(f), sub2: `${fmt(f.files)} files · ${riskWord(f.risk)} risk`,
      risk: f.risk, aria: `${f.self ? 'Files directly in' : 'Folder'} ${f.path}, ${fmt(f.symbols)} symbols, ${fmt(f.files)} files, ${riskWord(f.risk)} risk`,
      title: f.self ? `${f.path}: the files that sit directly in ${scopeName}` : f.path, open: f.self ? null : { type: 'folder', path: f.path }, data: f,
    });
  }
  for (const o of outside) {
    const p = lay.positions.get(o.path);
    nodes.push({
      key: 'o:' + o.path, id: o.path, shape: 'folder', outside: true, x: p.x, y: p.y, w: p.w, h: p.h, label: o.path, sub: `Outside ${scopeName}`, sub2: `${fmt(o.calls)} calls with this view`,
      aria: `Folder ${o.path}, outside ${scopeName}, ${fmt(o.calls)} calls with the folders here`, title: o.path, open: { type: 'folder', path: o.path }, data: null, outsideData: o,
    });
  }
  const lb = lay.bounds || { x: 0, y: 0, w: 0, h: 0 };
  if (hiddenCount > 0) {
    const sum = hidden.reduce((t, f) => t + f.symbols, 0);
    nodes.push({ key: 'more-folders', id: 'more-folders', shape: 'more', x: lb.x, y: lb.y + lb.h + 72 + (lay.lone.length ? 200 : 0), w: FOLDER_BOX.w, h: 40, label: moreWord(hiddenCount), sub: `${fmt(sum)} symbols`, aria: `Show ${fmt(hiddenCount)} more folders`, open: { type: 'expand' }, noSelect: true });
  }
  const byKey = new Map(nodes.map((n) => [n.id, n]));
  const rank = new Map([...edgesIn].sort((x, y) => y.calls - x.calls).map((e, i) => [e, i]));
  for (const e of edgesIn) {
    const a = byKey.get(e.from); const b = byKey.get(e.to);
    const geo = edgeBetween(a, b);
    const tier = dominantTier(e);
    edges.push({
      id: `${e.from}>${e.to}`, from: a.key, to: b.key, ...geo, tier, width: lineWidth(e.calls, maxCalls), pill: fmt(e.calls), minor: rank.get(e) >= 8, calls: e.calls, data: e,
      aria: `${e.from} calls ${e.to} ${fmt(e.calls)} times: ${e.exact} exact, ${e.high} high, ${e.medium} medium, ${e.low} low`,
    });
  }
  if (lay.lone.length) decor.push({ t: 'text', x: 0, y: (lay.loneTop || 0) - 16, cls: 'gx-hdr', text: `NO LINKS IN THIS VIEW · ${fmt(lay.lone.length)}` });
  const bounds = boundsOf([...nodes, ...(lay.lone.length ? [{ x: 0, y: (lay.loneTop || 0) - 32, w: 0, h: 0 }] : [])]);
  const top = [...allEdges].sort((a, b) => b.calls - a.calls)[0];
  const notes = [];
  if (hiddenCount > 0) notes.push(`Drawing the ${fmt(visible.length)} largest of ${fmt(s.folders.length)} folders. Pick "+ more" for the rest.`);
  if (allEdges.length > edgesIn.length) notes.push(`Drawing the ${fmt(edgesIn.length)} strongest of ${fmt(allEdges.length)} links.`);
  if (s.truncated) notes.push('The server cut the answer short, so the weakest folders and links may be missing.');
  const inner = s.folders.filter((f) => !f.self).length;
  const innerLinks = allEdges.filter((e) => vis.has(e.from) && vis.has(e.to)).length;
  return {
    lens: 'folders', nodes, edges, decor, bounds,
    insight: visible.length
      ? `${scopeName === 'this project' ? 'This project' : scopeName} has ${plural(inner, 'folder')} inside${outside.length ? `, and they talk to ${plural(outside.length, 'folder')} outside it` : ''}${innerLinks ? `. ${plural(innerLinks, 'line')} join the folders inside` : ''}. Thicker lines mean more calls. Double-click a folder to go inside it.`
      : '',
    note: notes.join(' '),
    table: {
      groups: [
        { caption: `Calls between the folders in ${scopeName}`, columns: edgeColumns(), rows: s.edges.filter((e) => e.calls > 0 && e.from !== e.to && (listed.has(e.from) || listed.has(e.to))).map((e) => ({ id: `${e.from}>${e.to}`, from: shortPath(e.from), fromHref: e.from, to: shortPath(e.to), toHref: e.to, calls: e.calls, exact: e.exact, high: e.high, medium: e.medium, low: e.low, selId: `${e.from}>${e.to}` })).sort((a, b) => b.calls - a.calls), rowKey: (r) => r.id },
        { caption: `Folders in ${scopeName}`, columns: folderColumns(), rows: s.folders.map(folderRow), rowKey: (r) => r.id },
      ],
    },
    top: top ? { from: top.from, to: top.to, calls: top.calls } : null,
    counts: { folders: s.folders.length, links: allEdges.length, outside: outside.length },
  };
}

const shortPath = (p) => p;

function edgeColumns() {
  return [
    { key: 'from', label: 'From', type: 'link', mono: true }, { key: 'to', label: 'To', type: 'link', mono: true },
    { key: 'calls', label: 'Calls', align: 'right' }, { key: 'exact', label: 'Exact', align: 'right' }, { key: 'high', label: 'High', align: 'right' },
    { key: 'medium', label: 'Medium', align: 'right' }, { key: 'low', label: 'Low', align: 'right' },
  ];
}
function folderColumns() {
  return [
    { key: 'name', label: 'Folder', type: 'link', mono: true }, { key: 'files', label: 'Files', align: 'right' }, { key: 'symbols', label: 'Symbols', align: 'right' },
    { key: 'callsOut', label: 'Calls out', align: 'right' }, { key: 'callsIn', label: 'Calls in', align: 'right' }, { key: 'tested', label: 'Tested', align: 'right' }, { key: 'risk', label: 'Risk' },
  ];
}
function folderRow(f) {
  return { id: f.path, name: f.self ? `${f.path} (files here)` : f.path, nameHref: f.self ? '' : f.path, files: f.files, symbols: f.symbols, callsOut: f.callsOut, callsIn: f.callsIn, tested: f.testedPct === null ? 'n/a' : `${Math.round(f.testedPct)}%`, risk: riskWord(f.risk), selId: f.path };
}

// ---- Matrix -------------------------------------------------------------------------------------

export const MATRIX_MAX = 16;
const OTHER = '__other'; const OUTSIDE = '__outside';

/** @param {{focus: string, structure: any}} d @param {{links?: string}} v */
export function buildMatrixScene(d, v = {}) {
  const s = d.structure;
  const sorted = [...s.folders].sort((a, b) => b.symbols - a.symbols || a.path.localeCompare(b.path));
  const keep = sorted.slice(0, MATRIX_MAX);
  const rest = sorted.slice(MATRIX_MAX);
  const keepSet = new Set(keep.map((f) => f.path));
  const restSet = new Set(rest.map((f) => f.path));
  const groups = keep.map((f) => ({ id: f.path, label: folderLabel(f), folder: f }));
  if (rest.length) groups.push({ id: OTHER, label: `Other · ${fmt(rest.length)}`, folder: null });
  const gid = (p) => (keepSet.has(p) ? p : restSet.has(p) ? OTHER : OUTSIDE);
  const raw = new Map();
  for (const e of s.edges) {
    if (e.calls <= 0 || e.from === e.to) continue;
    const a = gid(e.from); const b = gid(e.to);
    if (a === OUTSIDE && b === OUTSIDE) continue;
    const k = a + '>' + b;
    const c = raw.get(k) || { from: a, to: b, calls: 0, exact: 0, high: 0, medium: 0, low: 0 };
    c.calls += e.calls; for (const t of TIERS) c[t] += e[t];
    raw.set(k, c);
  }
  if ([...raw.values()].some((c) => c.from === OUTSIDE || c.to === OUTSIDE)) groups.push({ id: OUTSIDE, label: 'Outside', folder: null });
  let cells = raw;
  if (v.links === 'top10' || v.links === 'top25') {
    const n = v.links === 'top10' ? 10 : 25;
    cells = new Map([...raw.entries()].sort((a, b) => b[1].calls - a[1].calls).slice(0, n));
  }
  // callers first: groups that call out more than they receive come first, so dependencies point down and to the right
  const out = new Map(groups.map((g) => [g.id, 0])); const inn = new Map(groups.map((g) => [g.id, 0]));
  for (const c of cells.values()) { out.set(c.from, (out.get(c.from) || 0) + c.calls); inn.set(c.to, (inn.get(c.to) || 0) + c.calls); }
  const lastRank = (id) => (id === OUTSIDE ? 2 : id === OTHER ? 1 : 0);
  groups.sort((a, b) => lastRank(a.id) - lastRank(b.id) || (out.get(b.id) - inn.get(b.id)) - (out.get(a.id) - inn.get(a.id)) || a.label.localeCompare(b.label));
  const n = groups.length;
  const lay = gridLayout(n);
  const max = Math.max(1, ...[...cells.values()].map((c) => c.calls));
  const nodes = []; const decor = [];
  const titleOf = (g) => (g.folder ? g.folder.path : g.id === OUTSIDE ? `Folders outside ${d.focus ? baseOf(d.focus) : 'this project'}, added up` : g.label);
  groups.forEach((g, i) => {
    decor.push({ t: 'text', x: lay.x0 - 12, y: lay.y0 + i * lay.pitch + 33, cls: 'gx-axis', anchor: 'end', text: clip(g.label, 26), title: titleOf(g) });
    decor.push({ t: 'text', x: lay.x0 + i * lay.pitch + 28, y: lay.y0 - 12, cls: 'gx-axis', anchor: 'start', rotate: -40, text: clip(g.label, 22), title: titleOf(g) });
  });
  for (const cell of lay.cells) {
    const a = groups[cell.r]; const b = groups[cell.c];
    const c = cells.get(a.id + '>' + b.id);
    if (!c) { nodes.push({ key: `e:${cell.r}:${cell.c}`, id: '', shape: 'cell-empty', x: cell.x, y: cell.y, w: cell.w, h: cell.h, noSelect: true, decorative: true }); continue; }
    const t = c.calls / max;
    const tier = dominantTier(c);
    nodes.push({
      key: `c:${cell.r}:${cell.c}`, id: `${a.id}>${b.id}`, shape: 'cell', x: cell.x, y: cell.y, w: cell.w, h: cell.h, label: fmt(c.calls), tier, intensity: t, dark: t > 0.45,
      aria: `${a.label} calls ${b.label} ${fmt(c.calls)} times: ${c.exact} exact, ${c.high} high, ${c.medium} medium, ${c.low} low`, title: `${a.label} → ${b.label}: ${fmt(c.calls)} calls`,
      open: a.folder && !a.folder.self ? { type: 'folder', path: a.folder.path } : null, data: { ...c, fromLabel: a.label, toLabel: b.label },
    });
  }
  decor.push({ t: 'text', x: lay.x0, y: lay.bounds.h + 28, cls: 'gx-hint', text: 'Rows call columns. Darker means more calls between the two groups.' });
  const best = [...cells.values()].sort((a, b) => b.calls - a.calls)[0];
  const label = (id) => (groups.find((g) => g.id === id) || {}).label || id;
  const tableRows = [...cells.values()].sort((a, b) => b.calls - a.calls).map((c) => ({ id: `${c.from}>${c.to}`, from: label(c.from), fromHref: c.from === OTHER || c.from === OUTSIDE ? '' : c.from, to: label(c.to), toHref: c.to === OTHER || c.to === OUTSIDE ? '' : c.to, calls: c.calls, exact: c.exact, high: c.high, medium: c.medium, low: c.low, selId: `${c.from}>${c.to}` }));
  const note = [rest.length ? `Showing the ${MATRIX_MAX} largest of ${fmt(s.folders.length)} folders. The other ${fmt(rest.length)} are added up in "Other".` : '', raw.size > cells.size ? `Showing the ${cells.size} strongest of ${raw.size} pairs.` : ''].filter(Boolean).join(' ');
  return {
    lens: 'matrix', nodes, edges: [], decor, bounds: { x: 0, y: 0, w: lay.bounds.w, h: lay.bounds.h + 44 },
    insight: best
      ? `${label(best.from)} calls ${label(best.to)} more than any other pair: ${plural(best.calls, 'call')}. Rows call columns. Darker means more calls.`
      : 'None of these folders call each other. Rows call columns.',
    note,
    table: { groups: [{ caption: `Calls between the folders in ${d.focus ? baseOf(d.focus) : 'this project'}, row calls column`, columns: edgeColumns(), rows: tableRows, rowKey: (r) => r.id }] },
    counts: { folders: s.folders.length, links: cells.size },
  };
}
function clip(s, n) { const t = String(s); return t.length > n ? t.slice(0, n - 1) + '…' : t; }

// ---- Risk ---------------------------------------------------------------------------------------

export const RISK_RECT = { x: 0, y: 0, w: 800, h: 560 };

/**
 * @param {{focus: string, structure: any}} d
 * @param {{expand?: number}} v how many tiles to draw before the rest is folded into one "+N more" tile
 */
export function buildRiskScene(d, v = {}) {
  const s = d.structure;
  const sorted = [...s.folders].sort((a, b) => b.symbols - a.symbols || a.path.localeCompare(b.path));
  const limit = Math.min(v.expand || 100, MAX_NODES - 1);
  const items = sorted.slice(0, limit);
  const rest = sorted.slice(limit);
  // area follows size, evened out (power 0.65) so a folder of a few symbols next to one of thousands is still a box you can read
  const weight = (n) => Math.pow(Math.max(0, n), 0.65);
  const tileItems = items.map((f) => ({ id: f.path, value: weight(f.symbols) }));
  if (rest.length) tileItems.push({ id: '__more', value: weight(rest.reduce((t, f) => t + f.symbols, 0)) / 2 });
  const tiles = treemap(tileItems, RISK_RECT);
  const nodes = items.map((f) => {
    const t = tiles.get(f.path);
    return {
      key: 'r:' + f.path, id: f.path, shape: 'tile', ...t, label: folderLabel(f), sub: `${fmt(f.symbols)} symbols · ${riskWord(f.risk)} risk`, risk: f.risk,
      aria: `${f.self ? 'Files directly in' : 'Folder'} ${f.path}, ${fmt(f.symbols)} symbols, ${riskWord(f.risk)} risk${f.testedPct === null ? '' : `, ${Math.round(f.testedPct)} percent tested`}`, title: f.path, open: f.self ? null : { type: 'folder', path: f.path }, data: f,
    };
  });
  if (rest.length) {
    const t = tiles.get('__more');
    nodes.push({ key: 'more-tiles', id: 'more-tiles', shape: 'more', ...t, label: moreWord(rest.length), sub: `${fmt(rest.reduce((a, f) => a + f.symbols, 0))} symbols`, aria: `Show more of the ${fmt(rest.length)} folders not drawn`, open: { type: 'expand' }, noSelect: true });
  }
  const high = s.folders.filter((f) => f.risk === 'high').length;
  const biggest = sorted[0];
  return {
    lens: 'risk', nodes, edges: [], decor: [], bounds: { ...RISK_RECT },
    insight: `Bigger boxes hold more code. Redder boxes are riskier to change.${s.folders.length ? ` ${plural(high, 'folder')} here ${high === 1 ? 'is' : 'are'} High risk${biggest ? `, and ${folderLabel(biggest)} is the largest` : ''}.` : ''}`,
    note: [rest.length ? `Drawing the ${fmt(items.length)} largest of ${fmt(s.folders.length)} folders. Pick "+ more" for the rest.` : '', s.truncated ? 'The server cut the answer short, so some folders may be missing.' : '', s.folders.length > 1 ? 'Sizes are evened out so small folders stay visible.' : ''].filter(Boolean).join(' '),
    table: { groups: [{ caption: `Folders in ${d.focus ? baseOf(d.focus) : 'this project'} by size and risk`, columns: folderColumns(), rows: s.folders.map(folderRow), rowKey: (r) => r.id }] },
    counts: { folders: s.folders.length, high },
  };
}

export { BOX, FOCUS, tierOf };
