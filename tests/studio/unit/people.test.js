import { test } from 'node:test';
import assert from 'node:assert/strict';
import {
  parseBusRow, parseBusfactor, leaveWord, agoWords, parseOwners, parseTests, testsWord, parseSqlTable, parseCalled, parseFolders,
  scatterPoints, labelRows, pool, CALLED_SQL, FOLDERS_SQL, mergeBusPages, windowWords, uniqueLabels, placeLabels,
} from '../../../internal/studio/assets/screens/people/parse.js';

// Real answer of the busfactor tool on the synthetic fixture.
const BUS = {
  index_revision: 1,
  items: [{ kind: 'directory', name: 'ledger', path: 'services/ledger/ledger', source: 'git', why: 'bus factor 1: 5 commit(s) by 1 name(s); A. Rao 100% (last change here 2026-11-21, idle 0d)' }],
  notes: [
    'Rows are ordered most concentrated first: the lowest bus factor, then the largest share held by one name, then the most commits.',
    'All 26 commit(s) reachable from HEAD were read (2025-12-03 to 2026-11-21).',
    '26 directory(ies) with fewer than 5 commits in this history were not measured: too few to say anything. They are unmeasured, not low risk.',
  ],
  summary: '1 of 1 measured directory(ies) listed, most concentrated first, from the last 26 commit(s) by 4 author name(s). Bus factor of 1: 1 of the 1 measured. 26 more had fewer than 5 commits and were not measured. All 26 commit(s) in scope taken together: bus factor 2.',
};

test('a busfactor row is read out of its why text', () => {
  const r = parseBusRow(BUS.items[0]);
  assert.equal(r.name, 'ledger');
  assert.equal(r.path, 'services/ledger/ledger');
  assert.equal(r.busFactor, 1);
  assert.equal(r.commits, 5);
  assert.equal(r.people, 1);
  assert.deepEqual(r.top, { name: 'A. Rao', share: 100 });
  assert.equal(r.last, '2026-11-21');
  assert.equal(r.idleDays, 0);
});

test('a row in a shape this parser does not know is kept, not guessed', () => {
  const r = parseBusRow({ kind: 'directory', name: 'x', path: 'a/x', why: 'something else entirely' });
  assert.equal(r.busFactor, null);
  assert.equal(r.top, null);
  assert.equal(leaveWord(r.busFactor).label, 'Not measured');
});

test('parseBusfactor reports the window, what was measured and what was not', () => {
  const d = parseBusfactor(BUS);
  assert.equal(d.rows.length, 1);
  assert.equal(d.commits, 26);
  assert.equal(d.authors, 4);
  assert.equal(d.listed, 1);
  assert.equal(d.measured, 1);
  assert.equal(d.unmeasured, 26);
  assert.equal(d.minCommits, 5);
  assert.equal(d.from, '2025-12-03');
  assert.equal(d.to, '2026-11-21');
  assert.equal(parseBusfactor({ items: [] }).rows.length, 0);
});

test('what happens if someone leaves follows the bus factor', () => {
  assert.equal(leaveWord(1).tone, 'crit');
  assert.equal(leaveWord(2).tone, 'warn');
  assert.equal(leaveWord(3).tone, 'ok');
  assert.match(leaveWord(1).label, /Only 1 person/);
});

test('agoWords says how long ago', () => {
  const now = Date.parse('2026-11-24T12:00:00Z');
  assert.equal(agoWords('2026-11-24', now), 'Today');
  assert.equal(agoWords('2026-11-23', now), 'Yesterday');
  assert.equal(agoWords('2026-11-21', now), '3 days ago');
  assert.equal(agoWords('2026-11-03', now), '3 weeks ago');
  assert.equal(agoWords('2026-05-24', now), '6 months ago');
  assert.equal(agoWords('nonsense', now), '');
});

// Real answer of the owners tool for ledger.New on the fixture.
test('owners are read with their share', () => {
  const people = parseOwners({ items: [
    { kind: 'person', name: 'A. Rao', path: 'x', why: 'changed 6 of the reached symbol(s) (75%) across 4 file(s), in 5 commit(s), most recently 2026-05-19' },
    { kind: 'person', name: 'M. Chen', path: 'y', why: 'changed 1 of the reached symbol(s) (12%) across 1 file(s), in 1 commit(s), most recently 2026-09-15' },
    { kind: 'candidate', name: 'New', path: 'z', why: 'ambiguous' },
  ] });
  assert.deepEqual(people.map((p) => [p.name, p.share]), [['A. Rao', 75], ['M. Chen', 12]]);
  assert.deepEqual(parseOwners(undefined), []);
});

// Real tests-tool answers on the fixture: a function with four proven tests, and one with a single name-only candidate.
test('tests are counted by proof, not by name', () => {
  const proven = parseTests({ items: [{ kind: 'test', confidence: 'exact', name: 'T1' }, { kind: 'test', confidence: 'exact', name: 'T2' }, { kind: 'test', confidence: 'exact', name: 'T3' }, { kind: 'test', confidence: 'exact', name: 'T4' }], page: { total: 4 } });
  assert.equal(proven.strong, 4);
  assert.deepEqual(testsWord(proven), { label: '4 tests', tone: 'ok' });
  const nominal = parseTests({ items: [{ kind: 'test', confidence: 'low', name: 'TestPost_WritesBothSides' }], page: { total: 1 } });
  assert.equal(nominal.strong, 0);
  assert.equal(nominal.weak, 1);
  assert.deepEqual(testsWord(nominal), { label: 'Name match only', tone: 'warn' });
  assert.deepEqual(testsWord(parseTests({ items: [], page: { total: 0 } })), { label: 'None', tone: 'crit' });
  assert.deepEqual(testsWord(parseTests({ items: [{ kind: 'test', confidence: 'high' }], page: { total: 1 } })), { label: '1 test', tone: 'warn' });
  assert.equal(testsWord(parseTests({ outcome: 'ambiguous_name', items: [{ kind: 'candidate' }] })).label, 'Not known');
});

const CALLED_TEXT = `Query returned 3 row(s):

| name | fqn | path | line | kind | callers |
|---|---|---|---|---|---|
| writeJSON | services/checkout-api/internal/api/json.go:writeJSON | services/checkout-api/internal/api/json.go | 19 | function | 6 |
| New | services/ledger/ledger/post.go:New | services/ledger/ledger/post.go | 24 | function | 5 |
| QueryContext | services/ledger/ledger/post.go:DB.QueryContext | services/ledger/ledger/post.go | 15 | method | 3 |
`;

const FOLDERS_TEXT = `Query returned 4 row(s):

| folder | calls_in | from_tests | from_other_folders |
|---|---|---|---|
| services/ledger/ledger/ | 16 | 4 | 9 |
| services/checkout-api/internal/payments/ | 18 | 6 | 8 |
| libs/payments-core/gateway/ | 2 | 0 | 2 |
| services/checkout-api/internal/gateway/ | 1 | 0 | 1 |
`;

test('the text table a graph answer prints is parsed into rows', () => {
  const rows = parseSqlTable(CALLED_TEXT);
  assert.equal(rows.length, 3);
  assert.equal(rows[0].name, 'writeJSON');
  assert.equal(rows[2].callers, '3');
  assert.deepEqual(parseSqlTable('Query returned 0 row(s):'), []);
  assert.deepEqual(parseSqlTable(''), []);
});

test('the most-called functions come out with path, line and callers', () => {
  const rows = parseCalled(CALLED_TEXT);
  assert.deepEqual(rows[1], { name: 'New', fqn: 'services/ledger/ledger/post.go:New', path: 'services/ledger/ledger/post.go', line: 24, kind: 'function', callers: 5 });
});

test('folder rows give the share of calls that come from tests, and tell same-named folders apart', () => {
  const f = parseFolders(FOLDERS_TEXT);
  assert.equal(f[0].folder, 'services/ledger/ledger');
  assert.equal(f[0].label, 'ledger');
  assert.equal(f[0].testedShare, 0.25);
  assert.equal(f[0].fromOther, 9);
  assert.equal(f[2].label, 'payments-core/gateway');
  assert.equal(f[3].label, 'internal/gateway');
});

test('scatter puts the riskiest untested folder in the danger zone and keeps everything on the page', () => {
  const S = scatterPoints(parseFolders(FOLDERS_TEXT));
  const ledger = S.points[0];
  assert.equal(ledger.tone, 'crit');
  assert.equal(S.points[2].tone, 'warn');
  for (const p of S.points) { assert.ok(p.x >= S.box.left && p.x <= S.box.right); assert.ok(p.y >= S.box.top && p.y <= S.box.bottom); }
  assert.ok(S.points[0].y < S.points[3].y, 'more calls from other folders sit higher');
  assert.equal(scatterPoints([]).points.length, 0);
});

test('labelRows never puts two labels on one another', () => {
  const rows = labelRows([{ x: 100, y: 100 }, { x: 110, y: 101 }, { x: 105, y: 99 }]);
  assert.equal(new Set(rows).size, 3);
});

test('the SQL asks only for what is shown and reads, never writes', () => {
  for (const q of [CALLED_SQL, FOLDERS_SQL]) {
    assert.match(q, /^SELECT /);
    assert.doesNotMatch(q, /\b(INSERT|UPDATE|DELETE|DROP|ATTACH|PRAGMA)\b/i);
    assert.ok(!q.includes('@@'), 'the file-name pattern is filled in');
  }
});

test('pool keeps order and never runs more than n at once', async () => {
  let running = 0; let peak = 0;
  const tasks = [0, 1, 2, 3, 4, 5].map((i) => async () => { running += 1; peak = Math.max(peak, running); await new Promise((r) => setTimeout(r, 5)); running -= 1; return i; });
  assert.deepEqual(await pool(tasks, 2), [0, 1, 2, 3, 4, 5]);
  assert.ok(peak <= 2);
});

// A current server pages the measured list and states the window as data.
const BUS_PAGED = {
  items: [
    { kind: 'directory', name: 'a', path: 'x/a', why: 'bus factor 1: 9 commit(s) by 2 name(s); A. Rao 90% (last change here 2026-11-21, idle 0d)' },
    { kind: 'directory', name: 'b', path: 'x/b', why: 'bus factor 2: 6 commit(s) by 3 name(s); B. Lee 50% (last change here 2026-10-01, idle 51d)' },
  ],
  summary: '2 of 5 measured directory(ies) listed, most concentrated first, from 40 commit(s) in the last 12 month(s) by 4 author name(s).',
  page: { offset: 0, limit: 2, total: 5, returned: 2, next_offset: 2 },
  history_window: { months: 12, since: '2025-11-21', from: '2025-12-03', to: '2026-11-21', commits: 40, budget: 5000, covered: true },
};

test('parseBusfactor reads the page and the time window', () => {
  const d = parseBusfactor(BUS_PAGED);
  assert.equal(d.measured, 5);
  assert.equal(d.listed, 2);
  assert.equal(d.nextOffset, 2);
  assert.equal(d.commits, 40);
  assert.equal(d.from, '2025-12-03');
  assert.deepEqual([d.window.months, d.window.covered, d.window.budget], [12, true, 5000]);
  const next = parseBusfactor({ ...BUS_PAGED, items: [BUS_PAGED.items[0]], page: { offset: 2, total: 5, returned: 1 } });
  assert.equal(next.nextOffset, null);
  const all = mergeBusPages(d, next);
  assert.equal(all.rows.length, 3);
  assert.equal(all.nextOffset, null);
  assert.equal(all.measured, 5);
});

test('the window is said in words: the period, or the budget that cut it short', () => {
  const d = parseBusfactor(BUS_PAGED);
  assert.equal(windowWords(d), 'Who changed it in the last 12 months: 40 commits, 2025-12-03 to 2026-11-21');
  const cut = { ...d, window: { ...d.window, covered: false, commits: 5000 } };
  assert.match(windowWords(cut), /newest 5000 commits .*commit budget ran out before 12 months/);
  const partial = { ...d, window: { ...d.window, covered: false, partial: true } };
  assert.match(windowWords(partial), /still being read/);
  assert.match(windowWords(parseBusfactor(BUS)), /last 26 commits/); // an older server: commit count only
});

test('folder labels grow parent segments only until they are unique', () => {
  const rows = uniqueLabels([
    { folder: 'a/app/services' }, { folder: 'b/app/services' }, { folder: 'c/web/services' }, { folder: 'lib' }, { folder: '' },
  ]);
  assert.deepEqual(rows.map((r) => r.label), ['a/app/services', 'b/app/services', 'web/services', 'lib', 'Root']);
  assert.equal(new Set(rows.map((r) => r.label)).size, rows.length);
});

test('placeLabels keeps every label clear of the others and of every dot', () => {
  // A tight cluster, as twelve folders with similar figures make.
  const pts = [[400, 200], [410, 204], [404, 210], [420, 200], [398, 196], [412, 214], [300, 120], [305, 122]]
    .map(([x, y], i) => ({ x, y, label: 'folder-name-' + i }));
  const spots = placeLabels(pts, { box: { w: 600, h: 290, left: 50 } });
  const box = (s) => {
    const l = s.anchor === 'end' ? s.x - s.w : s.anchor === 'middle' ? s.x - s.w / 2 : s.x;
    return { l, r: l + s.w, t: s.y - 12, b: s.y + 4 };
  };
  const hit = (a, b) => a.l < b.r && b.l < a.r && a.t < b.b && b.t < a.b;
  for (let i = 0; i < spots.length; i += 1) {
    for (let j = i + 1; j < spots.length; j += 1) assert.ok(!hit(box(spots[i]), box(spots[j])), 'labels ' + i + ' and ' + j + ' overlap');
    pts.forEach((p, j) => { if (j !== i) assert.ok(!hit(box(spots[i]), { l: p.x - 9, r: p.x + 9, t: p.y - 9, b: p.y + 9 }), 'label ' + i + ' covers dot ' + j); });
  }
});

// Scope everywhere: the people queries for one folder.
import { likePrefix, calledSqlIn, foldersSqlIn, FOLDERS_SQL as FOLDERS_ALL } from '../../../internal/studio/assets/screens/people/parse.js';

test('likePrefix escapes quotes and LIKE wildcards', () => {
  assert.equal(likePrefix("a_b/it's%/"), "'a\\_b/it''s\\%/%' ESCAPE '\\'");
});

test('calledSqlIn and foldersSqlIn filter by the folder; no folder keeps the whole-project query', () => {
  assert.match(calledSqlIn('svc/'), /f\.path LIKE 'svc\/%'/);
  assert.match(foldersSqlIn('svc/'), /df\.path LIKE 'svc\/%'/);
  assert.equal(foldersSqlIn(''), FOLDERS_ALL);
});
