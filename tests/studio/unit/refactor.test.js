import { test } from 'node:test';
import assert from 'node:assert/strict';
import {
  parseRename, parsePlan, toolMessage, parseTests, parsePatch, parseUnifiedDiff, parseInferred, parseEvidence, definitionLines, renameTiles, groupByFile,
  weakest, testCommand, buildRenameDiff, renameLine, splitAround, shortName, identifierOk, agentBrief,
  badNameReason, siteLines,
} from '../../../internal/studio/assets/screens/refactor/parse.js';

// Samples are answers of the synthetic fixture (payments-platform).
const RENAME_TEXT = [
  '=== SYSTEM METADATA ===',
  'Rename "PaymentService.Capture" (services/checkout-api/internal/payments/service.go:49) to "CapturePayment": 3 proven site(s) to change, 0 to review by hand. The plan is not complete.',
  'index_revision: 1  status: ready',
  'note: References spelled "Capture" in this index: 5. 3 bound to this definition, 2 bound to other definitions of the name.',
  'note: This plan is NOT complete. GraphLume returns the references it resolved.',
  'verdict: proven (exact=3)',
  'rename_apply: 3 site(s) — a compiler proved each binding; find the identifier on the line before editing',
  '  - services/checkout-api/internal/api/capture.go:19  [confidence=exact]',
  '  - services/checkout-api/internal/payments/service_test.go:61  [confidence=exact]',
  '  - services/checkout-api/internal/payments/service_test.go:73  [confidence=exact]',
  'rename_review: 0 site(s) — not proved; review each by hand',
  '',
  '=== INFERRED ===',
  '- calls CaptureHandler.Serve  services/checkout-api/internal/api/capture.go:19  [confidence=exact source=compiler]  (written as payments.PaymentService.Capture; go/types (built in))',
  '- calls TestCapture_Happy  services/checkout-api/internal/payments/service_test.go:61  [confidence=exact source=compiler]  (written as svc.Capture; go/types (built in))',
  '- calls TestCapture_Idempotent  services/checkout-api/internal/payments/service_test.go:73  [confidence=exact source=compiler]  (written as svc.Capture; go/types (built in))',
  '',
].join('\n');

const RENAME_RESULT = {
  items: [
    { confidence: 'exact', kind: 'calls', line: 19, name: 'CaptureHandler.Serve', path: 'services/checkout-api/internal/api/capture.go', source: 'compiler', why: 'written as payments.PaymentService.Capture; go/types (built in)' },
    { confidence: 'high', kind: 'calls', line: 40, name: 'RetryWorker.Run', path: 'services/checkout-api/internal/worker/retry.go', source: 'inferred', why: 'through an interface' },
  ],
  notes: ['References spelled "Capture" in this index: 5. 3 bound to this definition, 2 bound to other definitions of the name.', 'This plan is NOT complete. Search for the old name.'],
  page: { limit: 50, offset: 0, returned: 2, total: 2 },
  rename_plan: {
    apply: [{ confidence: 'exact', line: 19, path: 'services/checkout-api/internal/api/capture.go', why: 'written as payments.PaymentService.Capture; go/types (built in)' }],
    review: [{ confidence: 'high', line: 40, path: 'services/checkout-api/internal/worker/retry.go', why: 'through an interface' }],
    complete: false, warning: 'This plan is NOT complete. Search for the old name.',
  },
  summary: 'Rename "PaymentService.Capture" (services/checkout-api/internal/payments/service.go:49) to "CapturePayment": 1 proven site(s) to change, 1 to review by hand.',
  verdict: { status: 'proven' },
};

test('parseRename: text-only answer', () => {
  const p = parseRename({ text: RENAME_TEXT });
  assert.equal(p.status, 'plan');
  assert.equal(p.apply.length, 3);
  assert.equal(p.review.length, 0);
  assert.deepEqual(p.definition, { path: 'services/checkout-api/internal/payments/service.go', line: 49 });
  assert.equal(p.apply[0].name, 'CaptureHandler.Serve');
  assert.equal(p.apply[0].source, 'compiler');
  assert.equal(p.apply[2].line, 73);
  assert.equal(p.skipped, 2);
  assert.match(p.warning, /^This plan is NOT complete/);
});

test('parseRename: structured answer, names joined by path and line', () => {
  const p = parseRename({ text: '', result: RENAME_RESULT });
  assert.equal(p.apply.length, 1);
  assert.equal(p.review.length, 1);
  assert.equal(p.review[0].confidence, 'high');
  assert.equal(p.review[0].name, 'RetryWorker.Run');
  assert.equal(p.total, 2);
  assert.equal(p.skipped, 2);
});

test('parseRename: unknown symbol and ambiguous names are their own states', () => {
  const none = parseRename({ text: '=== SYSTEM METADATA ===\nNo symbol named "Nope" in the index.\n', result: { summary: 'No symbol named "Nope" in the index.' } });
  assert.equal(none.status, 'none');
  assert.match(none.summary, /No symbol named "Nope"/);
  const amb = parseRename({
    text: '', result: {
      outcome: 'ambiguous_name', summary: 'AMBIGUOUS — "Run" names 3 definitions.',
      items: [{ kind: 'candidate', name: 'Run', path: 'services/ledger/ledger/consumer.go', line: 21, why: 'method, 1 parameter(s), lines 21-40' }],
    },
  });
  assert.equal(amb.status, 'ambiguous');
  assert.deepEqual(amb.candidates, [{ name: 'Run', path: 'services/ledger/ledger/consumer.go', line: 21, why: 'method, 1 parameter(s), lines 21-40' }]);
});

test('parseRename: no reference recorded means nothing was skipped', () => {
  const p = parseRename({ text: '', result: { ...RENAME_RESULT, notes: ['No reference spelled "Writer" was recorded anywhere in this index.'] } });
  assert.equal(p.skipped, 0);
  const q = parseRename({ text: '', result: { ...RENAME_RESULT, notes: [] } });
  assert.equal(q.skipped, undefined);
});

test('renameTiles counts the grades of every site; groupByFile keeps the weakest grade', () => {
  const p = parseRename({ text: '', result: RENAME_RESULT });
  assert.deepEqual(renameTiles(p), { exact: 1, high: 1, decide: 0, skipped: 2 });
  const g = groupByFile([{ path: 'a.go', line: 1, confidence: 'exact', why: '' }, { path: 'a.go', line: 2, confidence: 'medium', why: '' }, { path: 'b.go', line: 3, confidence: 'exact', why: '' }]);
  assert.deepEqual(g.map((x) => [x.path, x.sites.length, x.weakest]), [['a.go', 2, 'medium'], ['b.go', 1, 'exact']]);
  assert.equal(weakest(['exact', 'high']), 'high');
  assert.equal(weakest([]), 'low');
});

test('parsePlan: risk, callers, reliability lead and steps', () => {
  const p = parsePlan({
    text: '', result: {
      summary: 'INCOMPLETE — main is named in 4 other place(s). Change plan for Capture (services/checkout-api/internal/payments/service.go:49): Risk HIGH or higher (60/100; the analysis was cut at depth 3), 3 direct caller(s) found, 9 total reached.',
      reliability: { level: 'incomplete', lead: 'main, on the path to it, is named in 4 other place(s) not recorded as calls.', reasons: ['INCOMPLETE FOR THIS SYMBOL — x'] },
      items: [
        { kind: 'target', name: 'Capture', path: 'services/checkout-api/internal/payments/service.go', line: 49, why: 'target' },
        { kind: 'plan_step', name: 'Step 3: update_caller', path: 'services/checkout-api/internal/api/capture.go', why: 'Update direct caller Serve' },
      ],
    },
  });
  assert.equal(p.risk, 'high');
  assert.equal(p.score, 60);
  assert.equal(p.direct, 3);
  assert.equal(p.reached, 9);
  assert.equal(p.status, 'incomplete');
  assert.match(p.incomplete, /^main, on the path/);
  assert.deepEqual(p.target, { path: 'services/checkout-api/internal/payments/service.go', line: 49 });
  assert.equal(p.steps.length, 1);
});

test('parseTests and testCommand', () => {
  const text = [
    '=== INFERRED ===',
    '- test TestCapture_Happy  services/checkout-api/internal/payments/service_test.go  [confidence=exact]  (calls it directly; found by graph)',
    '- test TestCaptureRoute_201  services/checkout-api/internal/api/capture_test.go  [confidence=exact]  (reaches it through 3 calls)',
    '- test TestRetryWorker_Backoff  services/checkout-api/internal/worker/retry_test.go  [confidence=medium]  (found by interface_dispatch)',
  ].join('\n');
  const t = parseTests({ text });
  assert.equal(t.tests.length, 3);
  assert.equal(t.tests[2].confidence, 'medium');
  // F10: runnable from the project root as given: each package from its own folder, so several Go modules work
  assert.equal(testCommand(t.tests), "(cd services/checkout-api/internal/payments && go test -run '^(TestCapture_Happy)$' .) && (cd services/checkout-api/internal/api && go test -run '^(TestCaptureRoute_201)$' .) && (cd services/checkout-api/internal/worker && go test -run '^(TestRetryWorker_Backoff)$' .)");
  assert.equal(testCommand([{ name: 'TestA', path: 'a_test.go' }, { name: 'TestB', path: 'b_test.go' }]), "go test -run '^(TestA|TestB)$' .");
  assert.equal(testCommand([{ name: 'x', path: 'src/a.test.ts' }]), '');
});

test('parsePatch: compile errors and broken callers; errors of the tool', () => {
  const ok = parsePatch({
    text: '', is_error: false, result: {
      summary: 'BREAKS THE BUILD: 1 new compile error(s) listed below.',
      verdict: { status: 'breaks_build' },
      notes: ['Go: the patched packages were type-checked with and without the patch; 1 error(s) are new with it.'],
      items: [
        { kind: 'function', name: 'Serve', path: 'services/checkout-api/internal/api/capture.go', line: 17, why: 'broken caller: target Capture: symbol deleted in proposed edit' },
        { kind: 'compile_error', confidence: 'exact', name: 'x', path: 'services/checkout-api/internal/api/capture.go', line: 19, why: 'stops compiling with the patch: h.svc.Capture undefined' },
      ],
    },
  });
  assert.equal(ok.status, 'ok');
  assert.equal(ok.verdict, 'breaks_build');
  assert.equal(ok.compileErrors.length, 1);
  assert.equal(ok.broken.length, 1);
  assert.equal(ok.newErrors, 1);
  const bad = parsePatch({ is_error: true, text: '=== SYSTEM METADATA ===\nerror_code: invalid_argument\nthe diff does not apply: no file in the diff\nhint: Pass a unified diff that applies to the working tree, or path and content.\n' });
  assert.equal(bad.status, 'error');
  assert.equal(bad.message, 'the diff does not apply: no file in the diff');
  assert.match(bad.hint, /^Pass a unified diff/);
});

const DIFF = [
  'diff --git a/services/checkout-api/internal/payments/service.go b/services/checkout-api/internal/payments/service.go',
  'index 48bde48..88b1a1b 100644',
  '--- a/services/checkout-api/internal/payments/service.go',
  '+++ b/services/checkout-api/internal/payments/service.go',
  '@@ -46,7 +46,7 @@ func (s *PaymentService) Get(ctx context.Context, id string) (core.Payment, erro',
  ' ',
  ' // Capture captures an authorised payment and posts it to the ledger. Calling it',
  ' // again with the same idempotency key returns the first result.',
  '-func (s *PaymentService) Capture(ctx context.Context, id, key string) (core.Payment, error) {',
  '+func (s *PaymentService) CapturePayment(ctx context.Context, id, key string) (core.Payment, error) {',
  ' \tif first, seen, err := s.idem.Check(ctx, key); err != nil {',
  '',
].join('\n');

test('parseUnifiedDiff: files, counts and line numbers', () => {
  const f = parseUnifiedDiff(DIFF);
  assert.equal(f.length, 1);
  assert.equal(f[0].path, 'services/checkout-api/internal/payments/service.go');
  assert.equal(f[0].adds, 1);
  assert.equal(f[0].dels, 1);
  assert.deepEqual(f[0].lines.map((l) => l.kind), ['ctx', 'ctx', 'ctx', 'del', 'add', 'ctx']);
  assert.equal(f[0].lines[3].n, 49);
  assert.equal(f[0].lines[4].n, 49);
  assert.equal(parseUnifiedDiff('nothing').length, 0);
});

test('definitionLines: numbers each line from the definition line, structured or text', () => {
  const excerpt = 'func (h *CaptureHandler) Serve(w http.ResponseWriter, r *http.Request) {\n\tid := r.PathValue("id")\n\tp, err := h.svc.Capture(r.Context(), id, "k")';
  const a = definitionLines({ text: '', result: { items: [{ path: 'capture.go', line: 17, excerpt }] } }, 'capture.go');
  assert.equal(a.get(17).startsWith('func (h *CaptureHandler)'), true);
  assert.match(a.get(19), /h\.svc\.Capture/);
  const text = '=== SOURCE EVIDENCE ===\nverbatim.\n\n--- capture.go:17 ---\n' + excerpt + '\n';
  const b = definitionLines({ text }, 'capture.go');
  assert.match(b.get(19), /h\.svc\.Capture/);
  assert.equal(definitionLines({ text }, 'other.go').size, 0);
  assert.equal(parseEvidence(text).get('capture.go:17').split('\n').length, 3);
});

test('renameLine replaces whole words only; splitAround marks them', () => {
  const r = renameLine('p, err := h.svc.Capture(r.Context(), id, key) // Capture twice; Captured', 'Capture', 'CapturePayment');
  assert.equal(r.count, 2);
  assert.equal(r.after, 'p, err := h.svc.CapturePayment(r.Context(), id, key) // CapturePayment twice; Captured');
  assert.equal(renameLine('nothing here', 'Capture', 'X').count, 0);
  assert.deepEqual(splitAround('a.Capture(b)', 'Capture'), ['a.', ['fx', 'Capture'], '(b)']);
  assert.deepEqual(splitAround('none', 'Capture'), ['none']);
});

test('shortName and identifierOk', () => {
  assert.equal(shortName('PaymentService.Capture'), 'Capture');
  assert.equal(shortName('Capture'), 'Capture');
  assert.equal(identifierOk('CapturePayment'), true);
  assert.equal(identifierOk('_x1'), true);
  assert.equal(identifierOk('Bad Name'), false);
  assert.equal(identifierOk('1abc'), false);
  assert.equal(identifierOk(''), false);
});

test('agentBrief lists the definition, the proved sites, the review sites and the limits', () => {
  const p = parseRename({ text: '', result: RENAME_RESULT });
  const b = agentBrief({ from: 'PaymentService.Capture', to: 'CapturePayment', definition: p.definition, apply: p.apply, review: p.review, notes: p.notes });
  assert.match(b, /^# Rename PaymentService\.Capture to CapturePayment\n/);
  assert.match(b, /- services\/checkout-api\/internal\/api\/capture\.go:19 \(in CaptureHandler\.Serve\) \[exact\]/);
  assert.match(b, /## Check these by hand \(not proved\)\n- services\/checkout-api\/internal\/worker\/retry\.go:40/);
  assert.match(b, /## Limits/);
});

test('parseInferred reads kind, name, location, attributes and why', () => {
  const [row] = parseInferred('=== INFERRED ===\n- calls A.B  x/y.go:9  [confidence=high source=compiler]  (why it is here)');
  assert.deepEqual(row, { kind: 'calls', name: 'A.B', path: 'x/y.go', line: 9, confidence: 'high', source: 'compiler', why: 'why it is here' });
});

test('buildRenameDiff: before/after pairs with one line of context, gaps, and lines it could not show', () => {
  const lines = new Map([[17, 'func (h *CaptureHandler) Serve(w, r) {'], [18, '\tid := r.PathValue("id")'], [19, '\tp, err := h.svc.Capture(r.Context(), id)'], [20, '\tif err != nil {'], [40, '\treturn s.Capture(ctx, id)'], [41, '}']]);
  const d = buildRenameDiff({ lines, changed: [19, 40, 99, 18], from: 'Capture', to: 'CapturePayment' });
  assert.deepEqual(d.rows.map((r) => r.kind + (r.n ?? '')), ['ctx18', 'del19', 'add19', 'ctx20', 'gap', 'del40', 'add40', 'ctx41']);
  assert.equal(d.shown, 2);
  assert.deepEqual(d.missing, [18, 99]);
  const del = d.rows.find((r) => r.kind === 'del' && r.n === 19);
  const add = d.rows.find((r) => r.kind === 'add' && r.n === 19);
  assert.deepEqual(del.spans, ['\tp, err := h.svc.', ['fx', 'Capture'], '(r.Context(), id)']);
  assert.deepEqual(add.spans, ['\tp, err := h.svc.', ['fx', 'CapturePayment'], '(r.Context(), id)']);
});

test('parsePlan: an ambiguous name lists its definitions; an unknown name has no target', () => {
  const amb = parsePlan({ text: '', result: { outcome: 'ambiguous_name', summary: 'AMBIGUOUS — "Run" names 3 definitions.', items: [{ kind: 'candidate', name: 'Run', path: 'a.go', line: 3, why: 'method' }] } });
  assert.equal(amb.ambiguous, true);
  assert.equal(amb.found, false);
  assert.deepEqual(amb.candidates, [{ name: 'Run', path: 'a.go', line: 3, why: 'method' }]);
  const none = parsePlan({ text: 'x', result: { summary: 'No symbol named "Nope" in the index.' } });
  assert.equal(none.ambiguous, false);
  assert.equal(none.found, false);
});

test('toolMessage: one plain line; a timeout says so', () => {
  assert.equal(toolMessage('=== SYSTEM METADATA ===\nerror_code: cancelled\nanalyse a..b: context deadline exceeded\nhint: The call was cancelled by the caller.\n'), 'The server ran out of time on this request (analyse a..b: context deadline exceeded).');
  assert.equal(toolMessage('=== SYSTEM METADATA ===\nerror_code: invalid_argument\nnothing to dry-run: pass diff\nhint: Pass diff.\n'), 'nothing to dry-run: pass diff');
  assert.equal(toolMessage(''), 'The tool reported an error.');
});

test('F09 badNameReason: the reason the tool refused a new name, in a sentence', () => {
  const text = '=== SYSTEM METADATA ===\nerror_code: invalid_argument\nnew_name is not a valid name here: "range" is a reserved word in Go and cannot name a definition\nhint: Choose a new_name ...';
  assert.equal(badNameReason(text), '"range" is a reserved word in Go and cannot name a definition.');
  assert.equal(badNameReason('something else failed'), '');
});

test('F08/F12 parseRename: each site carries its own line; the definition and the skipped sites come from the plan', () => {
  const p = parseRename({
    text: '', result: {
      summary: 'Rename "Capture" (a/service.go:49) to "Take": 2 proven site(s) to change, 0 to review by hand.',
      notes: ['References spelled "Capture" in this index: 4. 2 bound to this definition, 1 bound to other definitions of the name, 1 unresolved.'],
      rename_plan: {
        apply: [{ path: 'cmd/main.go', line: 334, confidence: 'exact', text: '\tjobs = append(jobs, svc.Capture(ctx))' }, { path: 'a/service_test.go', line: 12, confidence: 'exact' }],
        review: [],
        definition: { path: 'a/service.go', line: 49, confidence: 'exact', text: 'func (s *S) Capture() {' },
        skipped: [{ path: 'b/other.go', line: 7, confidence: 'exact', why: 'bound to the other method Capture at b/gateway.go:3', text: 'g.Capture()' }],
      },
      items: [],
    },
  });
  assert.equal(p.apply[0].text, '\tjobs = append(jobs, svc.Capture(ctx))');
  assert.equal(p.apply[1].text, undefined);
  assert.deepEqual(p.definition, { path: 'a/service.go', line: 49, text: 'func (s *S) Capture() {' });
  assert.equal(p.skipped, 1);
  assert.equal(p.skippedSites.length, 1);
  assert.match(p.skippedSites[0].why, /bound to the other method/);
  const lines = siteLines(p);
  assert.equal(lines.get('cmd/main.go').get(334), '\tjobs = append(jobs, svc.Capture(ctx))');
  assert.equal(lines.get('a/service.go').get(49), 'func (s *S) Capture() {');
  assert.equal(lines.has('a/service_test.go'), false);
  // a site deep in a long function still gets its removed/added pair
  const d = buildRenameDiff({ lines: lines.get('cmd/main.go'), changed: [334], from: 'Capture', to: 'Take' });
  assert.equal(d.shown, 1);
  assert.deepEqual(d.rows.map((r) => r.kind), ['del', 'add']);
});
