// Parsers of the Guided tour screen. The tour document is the output of `graphlume tour --json` on the public fixture.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import {
  TOUR_ID, splitWhere, parseTour, describeStop, parseDefinition, highlightLine, parseAdrs, adrLabel, adrTone,
} from '../../../internal/studio/assets/screens/tour/parse.js';

const TOUR = {
  index_revision: 1,
  stops: [
    { entry: 'main', where: 'services/ledger/cmd/ledger/main.go:13', steps: [
      { name: 'New', depth: 1, confidence: 'exact', called_at: 'services/ledger/cmd/ledger/main.go:20' },
      { name: 'NewConsumer', depth: 1, confidence: 'exact', called_at: 'services/ledger/cmd/ledger/main.go:21' },
      { name: 'NewReader', depth: 2, confidence: 'exact', called_at: 'services/ledger/ledger/consumer.go:22' },
    ] },
    { entry: 'Serve', where: 'services/checkout-api/internal/api/routes.go:33',
      routes: ['GET /v1/payments/{id}', 'POST /v1/payments', 'POST /v1/payments/{id}/capture', 'POST /v1/payments/{id}/refund'],
      steps: [{ name: 'writeJSON', depth: 1, confidence: 'exact', called_at: 'services/checkout-api/internal/api/routes.go:34' }] },
    { entry: 'Health', where: 'services/checkout-api/internal/api/routes.go:30', routes: ['GET /healthz'] },
  ],
};

test('TOUR_ID and splitWhere', () => {
  assert.equal(TOUR_ID, 'entry-points');
  assert.deepEqual(splitWhere('services/ledger/cmd/ledger/main.go:13'), { path: 'services/ledger/cmd/ledger/main.go', line: 13 });
  assert.deepEqual(splitWhere('C:/x/y.go:7'), { path: 'C:/x/y.go', line: 7 });
  assert.deepEqual(splitWhere('no-line'), { path: 'no-line', line: null });
});

test('parseTour: numbered stops; a stop with no steps or routes still parses', () => {
  const t = parseTour(TOUR);
  assert.equal(t.stops.length, 3);
  assert.deepEqual(t.stops.map((s) => [s.n, s.entry, s.line]), [[1, 'main', 13], [2, 'Serve', 33], [3, 'Health', 30]]);
  assert.deepEqual(t.stops[0].steps[2], { name: 'NewReader', depth: 2, confidence: 'exact', path: 'services/ledger/ledger/consumer.go', line: 22, calledAt: 'services/ledger/ledger/consumer.go:22' });
  assert.deepEqual(t.stops[2].steps, []);
  assert.equal(t.stops[1].routes.length, 4);
  assert.equal(parseTour(null), null);
  assert.equal(parseTour({ stops: 'x' }), null);
  assert.deepEqual(parseTour({ stops: [] }).stops, []);
});

test('describeStop: only facts from the stop', () => {
  const t = parseTour(TOUR);
  assert.equal(describeStop(t.stops[0]), 'Entry point main starts at services/ledger/cmd/ledger/main.go:13. It calls New and NewConsumer, and those go on to call NewReader.');
  assert.match(describeStop(t.stops[1]), /It serves 4 routes: GET \/v1\/payments\/\{id\}, POST \/v1\/payments, /);
  assert.match(describeStop(t.stops[2]), /It serves GET \/healthz\. The index holds no call from it/);
});

test('parseDefinition: numbers the excerpt from the definition line', () => {
  const d = parseDefinition({ result: { items: [{ kind: 'method', name: 'Serve', path: 'services/checkout-api/internal/api/routes.go', line: 33,
    excerpt: 'func (Health) Serve(w http.ResponseWriter, _ *http.Request) {\n\twriteJSON(w, http.StatusOK, map[string]string{"status": "ok"})\n}' }] } });
  assert.equal(d.line, 33);
  assert.deepEqual(d.lines.map((l) => l.n), [33, 34, 35]);
  assert.equal(d.lines[1].text, '    writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})');
  assert.equal(parseDefinition({ result: { items: [{ name: 'x' }] } }), null);
  assert.equal(parseDefinition(null), null);
});

test('highlightLine: keeps the text exactly and marks keywords, calls, strings, comments', () => {
  const line = 'func (Health) Serve(w http.ResponseWriter) { writeJSON(w, "ok") } // done';
  const spans = highlightLine(line);
  assert.equal(spans.map((s) => (Array.isArray(s) ? s[1] : s)).join(''), line);
  const tokens = spans.filter(Array.isArray);
  assert.deepEqual(tokens.filter((t) => t[0] === 'kw').map((t) => t[1]), ['func']);
  assert.deepEqual(tokens.filter((t) => t[0] === 'fx').map((t) => t[1]), ['Serve', 'writeJSON']);
  assert.deepEqual(tokens.filter((t) => t[0] === 'str').map((t) => t[1]), ['"ok"']);
  assert.deepEqual(tokens.filter((t) => t[0] === 'cm').map((t) => t[1]), ['// done']);
  assert.deepEqual(highlightLine(''), []);
  assert.equal(highlightLine('\t\tx := 1').map((s) => (Array.isArray(s) ? s[1] : s)).join(''), '\t\tx := 1');
});

// Shape from internal/arch/adr/adr.go (Record), the output of `graphlume arch adr --json`. The fixture has no ADR files,
// so these records are written to that struct, not taken from an answer.
test('parseAdrs: records of the adr tool; unnumbered, empty and malformed ones', () => {
  const adrs = parseAdrs({ adrs: [
    { number: 14, title: 'Capture must be idempotent', status: 'accepted', date: '2026-03-01', path: 'docs/adr/0014-capture.md', summary: 'A retry must never charge twice.', supersedes: [3, 0] },
    { number: 0, title: 'Notes on retries', status: '', date: '', path: 'docs/decisions/retries.md' },
    { number: 5, status: 'proposed' },
    null,
  ] });
  assert.equal(adrs.length, 2);
  assert.deepEqual(adrs[0], { number: 14, title: 'Capture must be idempotent', status: 'accepted', date: '2026-03-01', path: 'docs/adr/0014-capture.md', supersedes: [3], summary: 'A retry must never charge twice.' });
  assert.equal(adrLabel(adrs[0]), 'ADR-14');
  assert.equal(adrLabel(adrs[1]), '');
  assert.equal(adrs[1].summary, '');
  assert.deepEqual(parseAdrs({ adrs: [] }), []);
  assert.deepEqual(parseAdrs(null), []);
  assert.deepEqual(parseAdrs({ items: [{ title: 'x' }] }), []);
});

test('adrTone', () => {
  assert.equal(adrTone('accepted'), 'ok');
  assert.equal(adrTone('Superseded'), 'warn');
  assert.equal(adrTone('proposed'), 'default');
  assert.equal(adrTone(''), 'default');
});
