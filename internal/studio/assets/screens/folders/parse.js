// Parsing and pure logic for Folders and modules. No DOM here, so it is unit tested (tests/studio/unit/folders.test.js).
//
// The `structure` tool answers (contract):
//   args   { path, depth, include_subfolders, min_confidence, limit }
//   result { root, folders: [{ path, name, kind: 'folder'|'module', language?, files, symbols, calls_out, calls_in,
//            tested_pct?, risk: 'low'|'medium'|'high', owners?: [{ name, share }] }],
//            edges: [{ from, to, calls, exact, high, medium, low }], truncated, next_offset? }
// Nothing is invented: a field the answer does not carry stays null and the screen says so.

import { normalizePath, parentOf, baseName } from '../navigation/scope.js';

/** @typedef {{path: string, name: string, kind: 'folder'|'module', language: string, files: number|null, symbols: number|null,
 *   callsOut: number|null, callsIn: number|null, testedPct: number|null, risk: 'low'|'medium'|'high'|'unknown',
 *   owners: {name: string, share: number|null}[]}} Folder */
/** @typedef {{from: string, to: string, calls: number, exact: number, high: number, medium: number, low: number}} Edge */
/** @typedef {{root: string, folders: Folder[], edges: Edge[], truncated: boolean, nextOffset: number|null, total: number|null, notes: string[], hasEdges: boolean}} Structure */

const num = (v) => (v === null || v === undefined || v === '' || Number.isNaN(Number(v)) ? null : Number(v));
const pick = (o, ...keys) => { for (const k of keys) if (o[k] !== undefined && o[k] !== null) return o[k]; return undefined; };

/** 'high' | 'High' | 'HIGH' -> 'high'; anything else is 'unknown' (never guessed). */
export function riskOf(v) {
  const s = String(v ?? '').toLowerCase();
  return s === 'low' || s === 'medium' || s === 'high' ? s : s === 'med' ? 'medium' : 'unknown';
}

/** Share of the folder's files that tests reach, a whole percentage 0..100 (`tested_pct`), or null when the answer has none. */
export function testedPercent(v) {
  const n = num(v);
  return n === null ? null : Math.max(0, Math.min(100, n));
}

/** @returns {Folder} */
export function parseFolder(raw) {
  const path = normalizePath(String(pick(raw, 'path', 'dir', 'folder') ?? ''));
  const owners = Array.isArray(raw.owners)
    ? raw.owners.map((o) => (typeof o === 'string' ? { name: o, share: null } : { name: String(pick(o, 'name', 'owner', 'author') ?? ''), share: num(o && o.share) })).filter((o) => o.name)
    : [];
  return {
    path,
    name: String(pick(raw, 'name') ?? baseName(path)),
    kind: String(raw.kind).toLowerCase() === 'module' ? 'module' : 'folder',
    language: String(pick(raw, 'language', 'lang') ?? ''),
    files: num(raw.files),
    symbols: num(raw.symbols),
    callsOut: num(pick(raw, 'calls_out', 'callsOut')),
    callsIn: num(pick(raw, 'calls_in', 'callsIn')),
    testedPct: testedPercent(pick(raw, 'tested_pct', 'testedPct')),
    risk: riskOf(raw.risk),
    owners,
  };
}

/** @returns {Edge} */
function parseEdge(raw) {
  return {
    from: normalizePath(String(pick(raw, 'from', 'source') ?? '')), to: normalizePath(String(pick(raw, 'to', 'target') ?? '')),
    calls: num(raw.calls) ?? 0, exact: num(raw.exact) ?? 0, high: num(raw.high) ?? 0, medium: num(raw.medium) ?? 0, low: num(raw.low) ?? 0,
  };
}

/**
 * The data of a `structure` answer. Tolerant of the root being a string or an object, and of the root itself
 * being listed among the folders (it is then taken out of the list).
 * @returns {Structure}
 */
export function parseStructure(data) {
  const d = data && typeof data === 'object' ? data : {};
  const rootRaw = d.root;
  const root = normalizePath(typeof rootRaw === 'string' ? rootRaw : rootRaw && typeof rootRaw === 'object' ? String(pick(rootRaw, 'path', 'name') ?? '') : '');
  const seen = new Set();
  const folders = [];
  for (const raw of Array.isArray(d.folders) ? d.folders : []) {
    if (!raw || typeof raw !== 'object') continue;
    const f = parseFolder(raw);
    if (!f.path || f.path === root || seen.has(f.path)) continue;
    seen.add(f.path);
    folders.push(f);
  }
  const edges = (Array.isArray(d.edges) ? d.edges : []).filter((e) => e && typeof e === 'object').map(parseEdge).filter((e) => e.from && e.to);
  const notes = (Array.isArray(d.notes) ? d.notes : []).filter((n) => typeof n === 'string' && n.trim());
  return { root, folders, edges, truncated: !!d.truncated, nextOffset: num(d.next_offset ?? d.nextOffset), total: num(d.total_folders ?? d.total), notes, hasEdges: Array.isArray(d.edges) };
}

/** The folders that are direct children of `parent` (a request with depth > 1 returns deeper folders too). */
export function childrenOf(folders, parent) {
  const p = normalizePath(parent);
  return folders.filter((f) => parentOf(f.path) === p);
}

// ---- sorting ------------------------------------------------------------------------------------------

/** The Sort by menu: id, words, comparator key. 'used' (most depended on) is the default and is not written to the URL. */
export const SORTS = [
  { id: 'used', label: 'Most depended on' },
  { id: 'symbols', label: 'Most symbols' },
  { id: 'files', label: 'Most files' },
  { id: 'calls', label: 'Most calls out' },
  { id: 'risk', label: 'Highest risk' },
  { id: 'tested', label: 'Least tested' },
  { id: 'name', label: 'Name' },
];
export const DEFAULT_SORT = 'used';

export function sortLabel(id) { return (SORTS.find((s) => s.id === id) || SORTS[0]).label; }
export function validSort(id) { return SORTS.some((s) => s.id === id) ? id : DEFAULT_SORT; }

const RISK_RANK = { high: 3, medium: 2, low: 1, unknown: 0 };

/** A new array in the order of `sort`. Ties fall back to name so the order is stable. A missing figure sorts last. */
export function sortFolders(folders, sort = DEFAULT_SORT) {
  const byName = (a, b) => a.name.localeCompare(b.name, 'en', { numeric: true });
  const desc = (get) => (a, b) => {
    const x = get(a); const y = get(b);
    if (x === null && y === null) return byName(a, b);
    if (x === null) return 1;
    if (y === null) return -1;
    return y - x || byName(a, b);
  };
  const asc = (get) => (a, b) => {
    const x = get(a); const y = get(b);
    if (x === null && y === null) return byName(a, b);
    if (x === null) return 1;
    if (y === null) return -1;
    return x - y || byName(a, b);
  };
  const cmp = {
    used: desc((f) => f.callsIn), symbols: desc((f) => f.symbols), files: desc((f) => f.files), calls: desc((f) => f.callsOut),
    risk: desc((f) => (f.risk === 'unknown' ? null : RISK_RANK[f.risk])), tested: asc((f) => f.testedPct), name: byName,
  }[validSort(sort)];
  return [...folders].sort(cmp);
}

// ---- display words ------------------------------------------------------------------------------------

const LANG = { go: 'Go', golang: 'Go', typescript: 'TS', ts: 'TS', tsx: 'TS', javascript: 'JS', js: 'JS', python: 'Py', py: 'Py', rust: 'Rs', java: 'Java', kotlin: 'Kt', csharp: 'C#', 'c#': 'C#', ruby: 'Rb', php: 'PHP', swift: 'Sw', cpp: 'C++', 'c++': 'C++', c: 'C' };

/** The short badge for a language: 'go' -> 'Go', 'typescript' -> 'TS'. An unknown language is its first two letters. '' when unknown. */
export function languageBadge(language) {
  const s = String(language || '').trim().toLowerCase();
  if (!s) return '';
  return LANG[s] || s.slice(0, 2).replace(/^./, (c) => c.toUpperCase());
}

export const RISK_WORDS = { low: 'Low', medium: 'Medium', high: 'High', unknown: 'Unknown' };
export const RISK_TONE = { low: 'default', medium: 'warn', high: 'crit', unknown: 'line' };

/** The tone of the Tested bar: green from 60% up, amber below. */
export function testedTone(pct) { return pct === null ? '' : pct >= 60 ? 'ok' : 'warn'; }

// ---- edges: "It calls" and "Used by" --------------------------------------------------------------------

/**
 * What a folder calls and what calls it, from every edge the screen has loaded (a union, so a folder that was
 * listed in two answers is counted once). Sorted by calls, most first; ties by path.
 * @param {Edge[]} edges
 * @param {string} path
 */
export function relationsOf(edges, path) {
  const p = normalizePath(path);
  const out = new Map();
  const into = new Map();
  for (const e of edges) {
    if (e.from === p && e.to !== p) out.set(e.to, { path: e.to, calls: e.calls });
    if (e.to === p && e.from !== p) into.set(e.from, { path: e.from, calls: e.calls });
  }
  const order = (m) => [...m.values()].sort((a, b) => b.calls - a.calls || a.path.localeCompare(b.path));
  return { calls: order(out), usedBy: order(into) };
}

/** Merge edge lists keeping one entry per (from, to) pair; later answers win. */
export function mergeEdges(lists) {
  const m = new Map();
  for (const list of lists) for (const e of list) m.set(e.from + '\u0000' + e.to, e);
  return [...m.values()];
}

// ---- the tree ---------------------------------------------------------------------------------------

/**
 * Flatten the loaded tree into the rows that are visible.
 * @param {{
 *   groups: Map<string, {status: 'loading'|'ok'|'error', folders?: Folder[]}>,
 *   expanded: Set<string>, sort: string, root?: string }} s
 *   groups: answers by the folder that was asked about ('' is the project).
 * @returns {{folder: Folder, level: number, expanded: boolean, leaf: boolean, loading: boolean, failed: boolean}[]
 *   | {status: 'loading'|'error', level: number, parent: string}[]}
 */
export function visibleRows({ groups, expanded, sort }) {
  const rows = [];
  const walk = (parent, level) => {
    const g = groups.get(parent);
    if (!g) return;
    if (g.status === 'loading') { rows.push({ placeholder: 'loading', level, parent }); return; }
    if (g.status === 'error') { rows.push({ placeholder: 'error', level, parent }); return; }
    for (const f of sortFolders(childrenOf(g.folders, parent), sort)) {
      const open = expanded.has(f.path);
      const child = groups.get(f.path);
      const known = child && child.status === 'ok';
      const leaf = !!known && childrenOf(child.folders, f.path).length === 0;
      rows.push({ folder: f, level, expanded: open && !leaf, leaf, loading: open && child ? child.status === 'loading' : false, failed: open && child ? child.status === 'error' : false });
      if (open && !leaf) walk(f.path, level + 1);
    }
    if (g.truncated) {
      const n = childrenOf(g.folders, parent).length;
      rows.push({ placeholder: 'more', level, parent, busy: !!g.loadingMore, text: g.loadingMore ? 'Loading more folders…' : 'Showing ' + n + (g.total ? ' of ' + g.total : '') + ' folders here. Show more' });
    }
  };
  walk('', 0);
  return rows;
}

/** Find a folder among everything loaded. */
export function findFolder(groups, path) {
  const p = normalizePath(path);
  const g = groups.get(parentOf(p));
  return g && g.status === 'ok' ? g.folders.find((f) => f.path === p) || null : null;
}

/** The number of owners shown before "+n". */
export const OWNERS_SHOWN = 3;

/** Initials of an owner name for the avatar: 'Ada Lovelace' -> 'AL'. */
export function ownerInitials(name) {
  const parts = String(name || '').replace(/<.*>/, '').trim().split(/\s+/).filter(Boolean);
  if (!parts.length) return '?';
  return ((parts[0][0] || '') + (parts.length > 1 ? parts[parts.length - 1][0] : '')).toUpperCase();
}
