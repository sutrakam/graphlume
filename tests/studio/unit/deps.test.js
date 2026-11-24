import { test } from 'node:test';
import assert from 'node:assert/strict';
import {
  parseDeps, summarizeDeps, packageSub, parseVulns, reachWord, severityWord, sortFindings, parseLicences, licenceFamily, familyOf, sourceWord, sbomText, shares, licenceEvidence,
} from '../../../internal/studio/assets/screens/deps/parse.js';

// Real rows of `graphlume deps --json` on the synthetic fixture (a subset, in the tool's order).
const DEPS = {
  dependencies: [
    { SymbolID: 3, Name: '@types/lodash', Ecosystem: 'npm', Version: '4.14.202', Scope: 'dev', Manifest: 'apps/billing-web/package.json', Line: 13, Indirect: false, Importers: 0 },
    { SymbolID: 1, Name: 'lodash', Ecosystem: 'npm', Version: '4.17.15', Scope: 'runtime', Manifest: 'apps/billing-web/package.json', Line: 10, Indirect: false, Importers: 1 },
    { SymbolID: 82, Name: 'golang.org/x/net', Ecosystem: 'go', Version: 'v0.17.0', Scope: 'runtime', Manifest: 'services/checkout-api/go.mod', Line: 8, Indirect: false, Importers: 2 },
    { SymbolID: 83, Name: 'golang.org/x/text', Ecosystem: 'go', Version: 'v0.13.0', Scope: 'runtime', Manifest: 'services/checkout-api/go.mod', Line: 11, Indirect: true, Importers: 0 },
  ],
  index_revision: 1,
};

// Real answer of `graphlume vulns --json` with no advisories supplied.
const VULNS_UNCHECKED = {
  checked: false,
  declared_dependencies: 11,
  how_to_obtain_advisories: [
    'osv-scanner (https://google.github.io/osv-scanner/) writes OSV records for a project: `osv-scanner scan source --format json --output osv.json .`, then `graphlume vulns --advisories osv.json`',
    'one advisory as JSON from https://api.osv.dev/v1/vulns/<id>, saved to a file',
  ],
  index_revision: 1,
};

// Real answer of `graphlume vulns --advisories <dir> --json` on the fixture, over two synthetic advisory files (abbreviated).
const VULNS_CHECKED = {
  index_revision: 1,
  summary: { dependencies: 11, advisories: 2, advisories_naming_no_declared_dependency: 0, affected: 2, could_not_compare: 0, not_affected: 0, referenced: 0, imported_symbol_use_unknown: 2, not_imported: 0, import_use_unknown: 0 },
  findings: [
    {
      advisory: 'FIXTURE-GO-0001', summary: 'Synthetic advisory for the fixture: a crafted HTTP/2 request can exhaust memory', severity: 'high', advisory_file: 'a1.json',
      package: { ecosystem: 'go', name: 'golang.org/x/net', declared: 'v0.17.0', version: 'v0.17.0', scope: 'runtime', manifest: 'services/checkout-api/go.mod', line: 8 },
      status: 'affected', reason: 'v0.17.0 is in a range affected from the first release and before the fix 0.23.0', fixed_in: ['0.23.0'],
      reachability: { state: 'imported_symbol_use_unknown', detail: 'the vulnerable package is imported', import_mapping: 'exact', importing_files: [{ file: 'services/checkout-api/cmd/checkout-api/main.go', line: 19, import: 'golang.org/x/net/http2' }], importing_file_count: 1, advisory_symbols: ['golang.org/x/net/http2.Server.ServeConn'] },
    },
    {
      advisory: 'FIXTURE-NPM-0001', summary: 'Synthetic advisory for the fixture: prototype pollution in a utility', severity: 'moderate', advisory_file: 'a2.json',
      package: { ecosystem: 'npm', name: 'lodash', declared: '4.17.15', version: '4.17.15', scope: 'runtime', manifest: 'apps/billing-web/package.json', line: 10 },
      status: 'affected', reason: '4.17.15 is in a range affected from the first release and before the fix 4.17.21', fixed_in: ['4.17.21'],
      reachability: { state: 'imported_symbol_use_unknown', detail: 'imported; the advisory names no symbols', import_mapping: 'exact', importing_files: [{ file: 'apps/billing-web/src/pages/checkout.ts', line: 1, import: 'lodash/debounce' }], importing_file_count: 1 },
    },
  ],
  not_affected: [],
  advisories: { files_read: 2, records: 2 },
  caveats: ['Only DECLARED dependencies were checked: the ones a manifest names.'],
};

test('parseDeps reads the declared dependencies', () => {
  const d = parseDeps(DEPS);
  assert.equal(d.packages.length, 4);
  assert.deepEqual(d.packages[1], { key: '1:apps/billing-web/package.json:lodash', name: 'lodash', ecosystem: 'npm', version: '4.17.15', scope: 'runtime', manifest: 'apps/billing-web/package.json', line: 10, indirect: false, importers: 1 });
  assert.equal(d.packages[3].indirect, true);
  assert.deepEqual(parseDeps(null).packages, []);
});

test('summarizeDeps counts what the answer holds', () => {
  const s = summarizeDeps(parseDeps(DEPS).packages);
  assert.equal(s.declared, 4);
  assert.equal(s.runtime, 3);
  assert.equal(s.dev, 1);
  assert.equal(s.imported, 2);
  assert.equal(s.notImported, 2);
  assert.deepEqual(s.ecosystems, ['go', 'npm']);
});

test('packageSub joins version and manifest', () => {
  assert.equal(packageSub(parseDeps(DEPS).packages[2]), 'v0.17.0 · services/checkout-api/go.mod:8');
});

test('vulns with no advisories supplied is reported as not checked, with the tool’s own instructions', () => {
  const v = parseVulns(VULNS_UNCHECKED);
  assert.equal(v.checked, false);
  assert.equal(v.declared, 11);
  assert.equal(v.how.length, 2);
  assert.match(v.how[0], /osv-scanner/);
});

test('vulns findings carry package, fix and reachability', () => {
  const v = parseVulns(VULNS_CHECKED);
  assert.equal(v.checked, true);
  assert.equal(v.summary.affected, 2);
  assert.equal(v.summary.imported, 2);
  assert.equal(v.findings.length, 2);
  const f = v.findings[0];
  assert.equal(f.id, 'FIXTURE-GO-0001');
  assert.equal(f.package.name, 'golang.org/x/net');
  assert.equal(f.fixedIn[0], '0.23.0');
  assert.equal(f.reach.state, 'imported_symbol_use_unknown');
  assert.equal(f.reach.files[0].file, 'services/checkout-api/cmd/checkout-api/main.go');
  assert.equal(f.reach.files[0].line, 19);
  assert.equal(f.reach.count, 1);
  assert.deepEqual(f.reach.symbols, ['golang.org/x/net/http2.Server.ServeConn']);
  assert.equal(new Set(v.findings.map((x) => x.key)).size, 2, 'keys are unique');
  assert.equal(parseVulns(null), null);
});

test('reachability is put in plain words and never as a clearance', () => {
  assert.equal(reachWord('referenced').tone, 'crit');
  assert.equal(reachWord('imported_symbol_use_unknown').label, 'Imported');
  assert.match(reachWord('imported_symbol_use_unknown').text, /not a clearance/);
  assert.equal(reachWord('not_imported').label, 'Not imported');
  assert.equal(reachWord('whatever').label, 'Not known');
});

test('severity words come from the advisory, and a CVSS vector is not turned into a word', () => {
  assert.deepEqual(severityWord('high'), { label: 'High', tone: 'warn', title: 'high' });
  assert.equal(severityWord('moderate').label, 'Medium');
  assert.equal(severityWord('critical').tone, 'crit');
  assert.equal(severityWord('').label, 'Unrated');
  assert.equal(severityWord('CVSS:3.1/AV:N/AC:L').label, 'Rated');
});

test('sortFindings keeps the tool order for reach and sorts by name on request', () => {
  const v = parseVulns(VULNS_CHECKED);
  assert.deepEqual(sortFindings(v.findings, 'reach').map((f) => f.package.name), ['golang.org/x/net', 'lodash']);
  assert.deepEqual(sortFindings([...v.findings].reverse(), 'name').map((f) => f.package.name), ['golang.org/x/net', 'lodash']);
});

// Real answer of the licenses tool on the fixture (a subset): GraphLume reads no licence text, so every row says unknown.
const LICENCES = {
  by_ecosystem: { go: 7, npm: 4 },
  dependencies: [
    { direct: true, ecosystem: 'go', license: 'unknown', line: 6, manifest: 'services/checkout-api/go.mod', name: 'example.com/payments-platform/libs/payments-core', scope: 'runtime', version: 'v0.0.0' },
    { direct: false, ecosystem: 'go', license: 'unknown', line: 11, manifest: 'services/checkout-api/go.mod', name: 'golang.org/x/text', scope: 'runtime', version: 'v0.13.0' },
    { direct: true, ecosystem: 'npm', license: 'unknown', line: 10, manifest: 'apps/billing-web/package.json', name: 'lodash', scope: 'runtime', version: '4.17.15' },
  ],
  index_revision: 1, licenses_read: false, total: 11,
  note: 'GraphLume reads no licence text and infers no licence: a licence is a legal fact about a package, and a guess from a name would be wrong in exactly the cases that matter.',
};

test('licences that GraphLume has not read are reported as not recorded, never guessed', () => {
  const l = parseLicences(LICENCES);
  assert.equal(l.read, false);
  assert.equal(l.total, 11);
  assert.equal(l.rows.length, 3);
  assert.equal(l.withLicence, 0);
  assert.deepEqual(l.families, { permissive: 0, weak: 0, strong: 0, unknown: 0, none: 3 });
  assert.deepEqual(l.byEcosystem, [{ ecosystem: 'go', count: 7 }, { ecosystem: 'npm', count: 4 }]);
  assert.match(l.note, /reads no licence text/);
  assert.equal(l.rows[1].direct, false);
  assert.equal(parseLicences(null), null);
});

test('when licences are read they are grouped by family', () => {
  const l = parseLicences({ licenses_read: true, total: 5, dependencies: [
    { name: 'a', license: 'MIT' }, { name: 'b', license: 'LGPL-3.0-only' }, { name: 'c', license: 'MIT OR GPL-2.0-only' }, { name: 'd', license: 'Custom terms' }, { name: 'e', license: 'unknown' },
  ] });
  assert.equal(l.read, true);
  assert.deepEqual(l.families, { permissive: 1, weak: 1, strong: 1, unknown: 1, none: 1 });
  assert.equal(l.withLicence, 4);
});

// Answer shape of the licenses tool once it reads licences (captured on the fixture with a Go module cache present).
const READ = {
  licenses_read: true, total: 3, by_ecosystem: { go: 2, npm: 1 },
  summary: { by_category: { other: 0, permissive: 1, strong_copyleft: 0, unknown: 2, weak_copyleft: 0 }, by_confidence: { exact: 1 }, by_source: { 'declared-metadata': 0, 'license-file': 1, unknown: 2 } },
  dependencies: [
    { category: 'permissive', confidence: 'exact', direct: true, ecosystem: 'go', license: 'BSD-3-Clause', line: 8, manifest: 'services/checkout-api/go.mod', name: 'golang.org/x/net', path: '~/go/pkg/mod/golang.org/x/net@v0.17.0/LICENSE', scope: 'runtime', source: 'license-file', version: 'v0.17.0' },
    { category: 'unknown', direct: true, ecosystem: 'go', license: 'unknown', line: 6, manifest: 'services/checkout-api/go.mod', name: 'example.com/payments-platform/libs/payments-core', reason: 'not in the Go module cache (~/go/pkg/mod) or vendor/', scope: 'runtime', source: 'unknown', version: 'v0.0.0' },
    { category: 'unknown', direct: true, ecosystem: 'npm', license: 'unknown', line: 14, manifest: 'apps/billing-web/package.json', name: '@types/node', reason: 'not installed under node_modules, and no package-lock.json records its licence', scope: 'dev', source: 'unknown', version: '20.0.0' },
  ],
};

test('read licences carry the source, the certainty and, when unknown, the reason; counts come from the summary', () => {
  const l = parseLicences(READ);
  assert.equal(l.withLicence, 1);
  assert.deepEqual(l.families, { permissive: 1, weak: 0, strong: 0, unknown: 0, none: 2 });
  assert.deepEqual(l.rows.map((r) => [r.licence, r.family, r.source, r.grade, r.reason ? 'why' : '']), [
    ['BSD-3-Clause', 'permissive', 'license-file', 'exact', ''],
    ['', 'none', 'unknown', '', 'why'],
    ['', 'none', 'unknown', '', 'why'],
  ]);
  assert.deepEqual(l.bySource, [{ key: 'license-file', count: 1 }, { key: 'unknown', count: 2 }]);
  assert.deepEqual(l.byConfidence, [{ key: 'exact', count: 1 }]);
  assert.equal(sourceWord('license-file'), 'Licence file');
  assert.equal(sourceWord('declared-metadata'), 'Package metadata');
  assert.equal(familyOf('weak copyleft', 'MPL-2.0'), 'weak');
  assert.equal(familyOf('strong_copyleft', 'GPL-3.0-only'), 'strong');
  assert.equal(familyOf('other', 'Custom'), 'unknown');
});

test('licenceFamily groups by family and uses the strictest part of an expression', () => {
  assert.equal(licenceFamily('Apache-2.0'), 'permissive');
  assert.equal(licenceFamily('MPL-2.0'), 'weak');
  assert.equal(licenceFamily('AGPL-3.0-or-later'), 'strong');
  assert.equal(licenceFamily('MIT AND LGPL-2.1-only'), 'weak');
  assert.equal(licenceFamily(''), 'none');
});

test('sbomText saves the document itself', () => {
  const SBOM = { bomFormat: 'CycloneDX', specVersion: '1.5', components: [{ type: 'library', name: 'lodash', version: '4.17.15', purl: 'pkg:npm/lodash@4.17.15' }] };
  assert.equal(sbomText({ result: SBOM, text: 'ignored' }), JSON.stringify(SBOM, null, 2) + '\n');
  assert.equal(sbomText({ text: 'raw' }), 'raw');
});

test('licence shares always add up to 100 (largest remainder), never 101', () => {
  // The acceptance walk: 343 permissive, 3 weak copyleft, 33 unknown showed 91 + 1 + 9 = 101.
  const p = shares({ permissive: 343, weak: 3, strong: 0, unknown: 33 });
  assert.deepEqual(p, { permissive: 90, weak: 1, unknown: 9 });
  assert.equal(Object.values(p).reduce((a, b) => a + b, 0), 100);
  for (const c of [{ a: 1, b: 1, c: 1 }, { a: 2, b: 2, c: 2, d: 1 }, { a: 999, b: 1 }, { a: 5 }]) {
    assert.equal(Object.values(shares(c)).reduce((x, y) => x + y, 0), 100, JSON.stringify(c));
  }
  assert.deepEqual(shares({ a: 0 }), {});
});

test('a first-party module reads as this repository, and its evidence says why', () => {
  assert.equal(sourceWord('first-party'), 'This repository');
  const known = licenceEvidence({ licence: 'MIT', source: 'license-file', path: 'vendor/x/LICENSE', grade: 'high', manifest: 'go.mod', line: 4 });
  assert.deepEqual(known, [['Licence', 'MIT'], ['Read from', 'Licence file'], ['File', 'vendor/x/LICENSE'], ['Confidence', 'High'], ['Declared in', 'go.mod:4']]);
  const fp = licenceEvidence({ licence: '', source: 'first-party', reason: 'part of this repository', manifest: 'svc/go.mod' });
  assert.deepEqual(fp.map(([k]) => k), ['Licence', 'Read from', 'Why unknown', 'Declared in']);
  assert.equal(fp[1][1], 'This repository');
});
