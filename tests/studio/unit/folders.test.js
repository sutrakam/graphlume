import { test } from 'node:test';
import assert from 'node:assert/strict';
import {
  parseStructure, parseFolder, riskOf, testedPercent, childrenOf, sortFolders, validSort, visibleRows, findFolder,
  relationsOf, mergeEdges, languageBadge, ownerInitials, testedTone,
} from '../../../internal/studio/assets/screens/folders/parse.js';
import { squarify } from '../../../internal/studio/assets/screens/folders/treemap.js';

// The shape of a `structure` answer, with made-up numbers (a unit-test sample, not product data).
const ANSWER = {
  root: 'services',
  folders: [
    { path: 'services', name: '.', kind: 'folder', self: true, files: 1, symbols: 2, calls_out: 0, calls_in: 0, risk: 'low' },
    { path: 'services/a', name: 'a', kind: 'module', language: 'go', files: 10, symbols: 100, calls_out: 5, calls_in: 20, tested_pct: 60, risk: 'high', owners: [{ name: 'Ada Lovelace', share: 0.5 }, { name: 'Bo', share: 0.25 }] },
    { path: 'services/b', name: 'b', kind: 'folder', language: 'typescript', files: 4, symbols: 40, calls_out: 30, calls_in: 0, risk: 'medium' },
    { path: 'services/c', name: 'c', kind: 'folder', files: 2, symbols: 0, calls_out: 0, calls_in: 7, tested_pct: 0, risk: 'weird' },
  ],
  edges: [
    { from: 'services/b', to: 'services/a', calls: 12, exact: 10, high: 2, medium: 0, low: 0 },
    { from: 'services/a', to: 'libs', calls: 5, exact: 5, high: 0, medium: 0, low: 0 },
    { from: 'apps', to: 'services/a', calls: 8, exact: 0, high: 8, medium: 0, low: 0 },
    { from: '.', to: 'services/a', calls: 1, exact: 1, high: 0, medium: 0, low: 0 },
  ],
  truncated: true, next_offset: 3, total_folders: 9,
  notes: ['one', '', 3],
};

test('parseStructure: root, folders (the folder itself is not a row), edges, paging and notes', () => {
  const s = parseStructure(ANSWER);
  assert.equal(s.root, 'services');
  assert.deepEqual(s.folders.map((f) => f.path), ['services/a', 'services/b', 'services/c']);
  assert.equal(s.edges.length, 3, 'an edge from the project root "." has no folder to show');
  assert.equal(s.truncated, true);
  assert.equal(s.nextOffset, 3);
  assert.equal(s.total, 9);
  assert.deepEqual(s.notes, ['one']);
  assert.equal(s.hasEdges, true);
});

test('parseStructure: the root may be "." or an object; garbage gives an empty answer, never a throw', () => {
  assert.equal(parseStructure({ root: '.', folders: [] }).root, '');
  assert.equal(parseStructure({ root: { path: 'a/b' }, folders: [] }).root, 'a/b');
  for (const bad of [null, undefined, 'text', 5, [], { folders: 'x', edges: 7 }]) {
    const s = parseStructure(bad);
    assert.deepEqual([s.folders.length, s.edges.length, s.truncated], [0, 0, false]);
  }
  assert.equal(parseStructure({ folders: [] }).hasEdges, false, 'an answer without an edges list says so');
});

test('parseFolder: figures, kind, language, owners; a missing figure stays null and is never made up', () => {
  const f = parseFolder(ANSWER.folders[1]);
  assert.deepEqual([f.path, f.name, f.kind, f.language, f.files, f.symbols, f.callsOut, f.callsIn, f.testedPct, f.risk], ['services/a', 'a', 'module', 'go', 10, 100, 5, 20, 60, 'high']);
  assert.deepEqual(f.owners, [{ name: 'Ada Lovelace', share: 0.5 }, { name: 'Bo', share: 0.25 }]);
  const bare = parseFolder({ path: 'x/y' });
  assert.deepEqual([bare.name, bare.kind, bare.files, bare.symbols, bare.callsOut, bare.callsIn, bare.testedPct, bare.risk, bare.owners], ['y', 'folder', null, null, null, null, null, 'unknown', []]);
});

test('riskOf and testedPercent', () => {
  assert.equal(riskOf('High'), 'high');
  assert.equal(riskOf('med'), 'medium');
  assert.equal(riskOf('severe'), 'unknown');
  assert.equal(testedPercent(61), 61);
  assert.equal(testedPercent(0), 0);
  assert.equal(testedPercent(1), 1, 'tested_pct is a whole percentage: 1 is one percent');
  assert.equal(testedPercent(140), 100);
  assert.equal(testedPercent(undefined), null);
  assert.equal(testedTone(60), 'ok');
  assert.equal(testedTone(59), 'warn');
  assert.equal(testedTone(null), '');
});

test('childrenOf keeps only direct children', () => {
  const list = [{ path: 'a/b' }, { path: 'a/b/c' }, { path: 'a/d' }, { path: 'e' }];
  assert.deepEqual(childrenOf(list, 'a').map((f) => f.path), ['a/b', 'a/d']);
  assert.deepEqual(childrenOf(list, '').map((f) => f.path), ['e']);
});

test('sortFolders: every sort, ties by name, a missing figure last, input untouched', () => {
  const { folders } = parseStructure(ANSWER);
  const names = (sort) => sortFolders(folders, sort).map((f) => f.name);
  assert.deepEqual(names('used'), ['a', 'c', 'b']);
  assert.deepEqual(names('symbols'), ['a', 'b', 'c']);
  assert.deepEqual(names('files'), ['a', 'b', 'c']);
  assert.deepEqual(names('calls'), ['b', 'a', 'c']);
  assert.deepEqual(names('risk'), ['a', 'b', 'c'], 'high, medium, then not graded');
  assert.deepEqual(names('tested'), ['c', 'a', 'b'], 'least tested first; no figure last');
  assert.deepEqual(names('name'), ['a', 'b', 'c']);
  assert.deepEqual(folders.map((f) => f.name), ['a', 'b', 'c']);
  assert.equal(validSort('nonsense'), 'used');
});

test('visibleRows: open folders show their children, loading and error placeholders, and a "show more" row', () => {
  const f = (path, extra = {}) => parseFolder({ path, kind: 'folder', files: 1, symbols: 1, ...extra });
  const groups = new Map([
    ['', { status: 'ok', folders: [f('a'), f('b')] }],
    ['a', { status: 'ok', folders: [f('a/x'), f('a/y')], truncated: true, total: 5 }],
    ['b', { status: 'loading' }],
  ]);
  const rows = visibleRows({ groups, expanded: new Set(['a', 'b']), sort: 'name' });
  assert.deepEqual(rows.map((r) => (r.placeholder ? r.placeholder + '@' + r.level : r.folder.path + '@' + r.level)), ['a@0', 'a/x@1', 'a/y@1', 'more@1', 'b@0', 'loading@1']);
  assert.match(rows.find((r) => r.placeholder === 'more').text, /Showing 2 of 5/);
  groups.set('b', { status: 'error' });
  assert.equal(visibleRows({ groups, expanded: new Set(['b']), sort: 'name' }).pop().placeholder, 'error');
  // a folder that was opened and found empty is a leaf: no caret, not expanded
  groups.set('b', { status: 'ok', folders: [] });
  const leaf = visibleRows({ groups, expanded: new Set(['b']), sort: 'name' }).find((r) => r.folder && r.folder.path === 'b');
  assert.deepEqual([leaf.leaf, leaf.expanded], [true, false]);
});

test('findFolder looks in the answer for its parent', () => {
  const groups = new Map([['a', { status: 'ok', folders: [parseFolder({ path: 'a/x' })] }]]);
  assert.equal(findFolder(groups, 'a/x').name, 'x');
  assert.equal(findFolder(groups, 'a/zzz'), null);
  assert.equal(findFolder(groups, 'q/r'), null);
});

test('relationsOf: what a folder calls and what calls it, most calls first', () => {
  const { edges } = parseStructure(ANSWER);
  const r = relationsOf(edges, 'services/a');
  assert.deepEqual(r.calls, [{ path: 'libs', calls: 5 }]);
  assert.deepEqual(r.usedBy, [{ path: 'services/b', calls: 12 }, { path: 'apps', calls: 8 }]);
  assert.deepEqual(relationsOf(edges, 'nowhere'), { calls: [], usedBy: [] });
});

test('mergeEdges keeps one edge per pair, the later answer winning', () => {
  const a = [{ from: 'x', to: 'y', calls: 1 }];
  const b = [{ from: 'x', to: 'y', calls: 9 }, { from: 'y', to: 'x', calls: 2 }];
  assert.deepEqual(mergeEdges([a, b]).map((e) => e.calls).sort(), [2, 9]);
});

test('languageBadge and ownerInitials', () => {
  assert.equal(languageBadge('go'), 'Go');
  assert.equal(languageBadge('TypeScript'), 'TS');
  assert.equal(languageBadge('yaml'), 'Ya');
  assert.equal(languageBadge(''), '');
  assert.equal(ownerInitials('A. Rao'), 'AR');
  assert.equal(ownerInitials('Madonna'), 'M');
  assert.equal(ownerInitials(''), '?');
});

test('squarify: areas are proportional to values, tiles stay inside the box and do not overlap', () => {
  const items = [{ key: 'a', value: 60 }, { key: 'b', value: 30 }, { key: 'c', value: 6 }, { key: 'd', value: 4 }, { key: 'zero', value: 0 }];
  const rects = squarify(items, 3, 2);
  assert.equal(rects.length, 4, 'a zero value has no area');
  const total = rects.reduce((s, r) => s + r.w * r.h, 0);
  assert.ok(Math.abs(total - 1) < 1e-9, 'the tiles fill the whole box');
  for (const r of rects) {
    const want = items.find((i) => i.key === r.key).value / 100;
    assert.ok(Math.abs(r.w * r.h - want) < 1e-9, r.key + ' area');
    assert.ok(r.x >= -1e-9 && r.y >= -1e-9 && r.x + r.w <= 1 + 1e-9 && r.y + r.h <= 1 + 1e-9, r.key + ' inside');
  }
  for (let i = 0; i < rects.length; i++) {
    for (let j = i + 1; j < rects.length; j++) {
      const a = rects[i]; const b = rects[j];
      const overlap = Math.min(a.x + a.w, b.x + b.w) - Math.max(a.x, b.x) > 1e-9 && Math.min(a.y + a.h, b.y + b.h) - Math.max(a.y, b.y) > 1e-9;
      assert.equal(overlap, false, a.key + ' and ' + b.key + ' overlap');
    }
  }
  assert.deepEqual(squarify([], 3, 2), []);
  assert.deepEqual(squarify([{ key: 'x', value: -1 }]), []);
  assert.equal(squarify([{ key: 'only', value: 5 }]).length, 1);
});
