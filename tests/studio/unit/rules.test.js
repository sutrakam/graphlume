import { test } from 'node:test';
import assert from 'node:assert/strict';
import { parsePolicy, parseArch, buildRules, layoutLayers, humanize, suggestFix, toneOf, toSarif } from '../../../internal/studio/assets/screens/rules/parse.js';

// Real answers of `graphlume policy check --format json` and `graphlume arch --json` on the synthetic payments-platform fixture.
const POLICY = {
  evaluated: ['no_new_cycles', 'architecture'],
  violations: [
    { rule: 'architecture', rule_id: 'graphlume.policy.architecture', severity: 'error', message: 'architecture rule handlers-never-touch-the-database (high, forbidden): handlers -> store, PurgeKeys CALLS Exec', path: 'services/checkout-api/internal/api/admin.go', line: 25, confidence: 'exact', evidence: [{ path: 'services/checkout-api/internal/api/admin.go', line: 25, detail: 'go/types (built in)' }] },
    { rule: 'architecture', rule_id: 'graphlume.policy.architecture', severity: 'error', message: 'architecture rule handlers-never-touch-the-database (high, forbidden): handlers -> store, Serve CALLS Exec', path: 'services/checkout-api/internal/api/capture.go', line: 25, confidence: 'exact', evidence: [{ path: 'services/checkout-api/internal/api/capture.go', line: 25, detail: 'go/types (built in)' }] },
    { rule: 'architecture', rule_id: 'graphlume.policy.architecture', severity: 'error', message: 'architecture rule handlers-never-touch-the-database (high, forbidden): handlers -> store, Serve CALLS Query', path: 'services/checkout-api/internal/api/refund.go', line: 20, confidence: 'exact', evidence: [{ path: 'services/checkout-api/internal/api/refund.go', line: 20, detail: 'go/types (built in)' }] },
  ],
  base_rev: 'main', head_rev: 'HEAD', errors: 3, warnings: 0, passed: false,
};

const viol = (from, to, file, line) => ({ rule_id: 'handlers-never-touch-the-database', severity: 'high', verdict: 'forbidden', from_component: 'handlers', to_component: 'store', from_symbol: from, to_symbol: to, kind: 'CALLS', confidence: 'exact', file_path: file, line, detail: 'go/types (built in)' });
const ARCH = {
  architecture_declared: true,
  components: [{ name: 'handlers', symbols: 26, files: 6 }, { name: 'services', symbols: 35, files: 4 }, { name: 'store', symbols: 17, files: 2 }],
  crossings: [
    { from: 'handlers', to: 'store', count: 3, violation: true, weakest_confidence: 'exact' },
    { from: 'handlers', to: 'services', count: 9, violation: false, weakest_confidence: 'exact' },
    { from: 'services', to: 'handlers', count: 1, violation: false, weakest_confidence: 'exact' },
    { from: 'services', to: 'store', count: 3, violation: false, weakest_confidence: 'exact' },
    { from: 'store', to: 'services', count: 1, violation: false, weakest_confidence: 'exact' },
  ],
  violations: [viol('PurgeKeys', 'Exec', 'services/checkout-api/internal/api/admin.go', 25), viol('Serve', 'Exec', 'services/checkout-api/internal/api/capture.go', 25), viol('Serve', 'Query', 'services/checkout-api/internal/api/refund.go', 20)],
  data_paths: null, data_violations: null, unassigned_symbols: 213, edges_considered: 17, rules_evaluated: 1,
};

test('parsePolicy reads the check, and nothing else', () => {
  const p = parsePolicy(POLICY);
  assert.deepEqual(p.evaluated, ['no_new_cycles', 'architecture']);
  assert.equal(p.violations.length, 3);
  assert.equal(p.violations[0].path, 'services/checkout-api/internal/api/admin.go');
  assert.equal(p.violations[0].line, 25);
  assert.equal(p.errors, 3);
  assert.equal(p.passed, false);
  assert.equal(p.baseRev, 'main');
  assert.equal(parsePolicy(null), null);
  assert.equal(parsePolicy({}).violations.length, 0);
});

test('parseArch reads components, crossings and violations', () => {
  const a = parseArch(ARCH);
  assert.equal(a.declared, true);
  assert.deepEqual(a.components.map((c) => c.name), ['handlers', 'services', 'store']);
  assert.equal(a.crossings.find((c) => c.violation).count, 3);
  assert.equal(a.violations[1].fromSymbol, 'Serve');
  assert.equal(a.violations[1].file, 'services/checkout-api/internal/api/capture.go');
  assert.equal(a.unassigned, 213);
  assert.equal(parseArch(undefined), null);
});

test('humanize turns a rule id into a sentence', () => {
  assert.equal(humanize('handlers-never-touch-the-database'), 'Handlers never touch the database');
  assert.equal(humanize(''), '');
});

test('buildRules lists the cycle rule as passing and the architecture rule as failing, failing first', () => {
  const b = buildRules(parsePolicy(POLICY), parseArch(ARCH));
  assert.equal(b.hasPolicy, true);
  assert.equal(b.rules.length, 2);
  const [first, second] = b.rules;
  assert.equal(first.id, 'handlers-never-touch-the-database');
  assert.equal(first.tone, 'crit');
  assert.equal(first.count, 3);
  assert.equal(first.rows.length, 3);
  assert.equal(second.id, 'no_new_cycles');
  assert.equal(second.tone, 'ok');
  assert.deepEqual(b.counts, { pass: 1, warn: 0, fail: 1 });
  assert.deepEqual(b.groups.map((g) => g.id), ['structure']);
  assert.equal(first.rows[0].where, 'services/checkout-api/internal/api/admin.go:25');
  assert.equal(first.rows[0].what, 'PurgeKeys calls Exec in store');
  assert.equal(first.rows[2].focus, 'services/checkout-api/internal/api');
});

test('the suggested fix comes only from declared crossings', () => {
  const a = parseArch(ARCH);
  assert.equal(suggestFix(a, 'handlers', 'store'), 'Go through services, which already calls store.');
  assert.equal(suggestFix(a, 'store', 'nowhere'), '', 'no allowed route in between, so no hint');
  assert.equal(suggestFix(null, 'a', 'b'), '');
});

test('without the arch tool the policy alone still lists its rules', () => {
  const b = buildRules(parsePolicy(POLICY), null);
  const arch = b.rules.find((r) => r.type === 'architecture');
  assert.equal(arch.id, 'architecture');
  assert.equal(arch.count, 3);
  assert.equal(arch.tone, 'crit');
  assert.equal(arch.rows[0].what.startsWith('architecture rule handlers-never'), true);
});

test('an architecture that is declared but not in policy is listed and marked as not enforced', () => {
  const b = buildRules(parsePolicy({ evaluated: [], violations: [], base_rev: 'main', head_rev: 'HEAD', errors: 0, warnings: 0, passed: true }), parseArch(ARCH));
  assert.equal(b.rules.length, 1);
  assert.equal(b.rules[0].tone, 'warn');
  assert.match(b.rules[0].sub, /not in the pull-request check/);
});

test('no policy and no architecture gives no rules', () => {
  const b = buildRules(parsePolicy({ evaluated: [], violations: [], passed: true }), parseArch({ architecture_declared: false, components: [], crossings: [], violations: [] }));
  assert.equal(b.rules.length, 0);
  assert.equal(b.hasPolicy, false);
});

test('warnings are warnings and errors are failures', () => {
  assert.equal(toneOf(['warning']), 'warn');
  assert.equal(toneOf(['warning', 'error']), 'crit');
  assert.equal(toneOf([]), 'ok');
});

test('layoutLayers puts forbidden crossings below the boxes and allowed ones above or between', () => {
  const L = layoutLayers(parseArch(ARCH));
  assert.equal(L.boxes.length, 3);
  assert.equal(L.arcs.length, 5);
  const bad = L.arcs.filter((a) => a.violation);
  assert.equal(bad.length, 1);
  assert.equal(bad[0].count, 3);
  assert.ok(bad[0].labelY > L.boxes[0].y + L.boxes[0].h, 'the label of a forbidden crossing sits below the boxes');
  assert.ok(L.width >= 700 && L.height >= 170);
  assert.deepEqual(layoutLayers(null).boxes, []);
});

test('toSarif: one result per violation row, levels from the rule tone, nothing for passing rules', () => {
  const built = { rules: [
    { id: 'layering', title: 'Layering', headline: 'Handlers never touch the database', text: 't', tone: 'crit', rows: [{ file: 'api/a.go', line: 25, what: 'Serve calls Exec', confidence: 'exact' }, { file: 'api/b.go', line: 0, what: 'x' }] },
    { id: 'cycles', title: 'Cycles', tone: 'ok', rows: [] },
    { id: 'soft', title: 'Soft', tone: 'warn', rows: [{ file: '', line: 0, what: 'somewhere' }] },
  ] };
  const s = toSarif(built);
  assert.equal(s.version, '2.1.0');
  assert.deepEqual(s.runs[0].tool.driver.rules.map((r) => r.id), ['layering', 'soft']);
  const r = s.runs[0].results;
  assert.deepEqual(r.map((x) => [x.ruleId, x.level]), [['layering', 'error'], ['layering', 'error'], ['soft', 'warning']]);
  assert.deepEqual(r[0].locations[0].physicalLocation, { artifactLocation: { uri: 'api/a.go' }, region: { startLine: 25 } });
  assert.deepEqual(r[1].locations[0].physicalLocation, { artifactLocation: { uri: 'api/b.go' } });
  assert.equal(r[2].locations, undefined);
  assert.deepEqual(r[0].properties, { confidence: 'exact' });
});
