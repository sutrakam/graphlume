// Parsers of Settings and Setup: the languages and what proved their links. Samples come from the PUBLIC fixture workspace.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { parseLanguageStats, languageRows, shareText, shortShare } from '../../../internal/studio/assets/screens/settings/parse.js';
import { loadLanguages, languageName } from '../../../internal/studio/assets/screens/overview/kit.js';
import { ApiError, ToolNotRegisteredError } from '../../../internal/studio/assets/core/api.js';
import { languageProof, parseCoverage } from '../../../internal/studio/assets/screens/overview/parse.js';

const STATS = 'Query returned 4 row(s):\n\n| language | files | definitions | relationships |\n|---|---|---|---|\n| go | 34 | 170 | 464 |\n| yaml | 3 | 0 | 0 |\n| sql | 4 | 0 | 3 |\n| typescript | 3 | 9 | 16 |\n';
const COMPILER_FILES = 'Query returned 1 row(s):\n\n| language | tool | n |\n|---|---|---|\n| typescript | scip-typescript | 3 |\n';
const COMPILER_DETAILS = 'Query returned 2 row(s):\n\n| detail | n |\n|---|---|\n| go/types (built in) | 425 |\n| scip: scip-typescript v0.3.14 | 14 |\n';
const name = (x) => ({ go: 'Go', sql: 'SQL', typescript: 'TypeScript' }[x] || x);

test('parseLanguageStats', () => {
  assert.deepEqual(parseLanguageStats(STATS)[0], { language: 'go', files: 34, definitions: 170, relationships: 464 });
  assert.equal(parseLanguageStats('').length, 0);
});

test('languageRows (older server, no coverage table): Exact only when a compiler read every file; Go with no file count is not Exact', () => {
  const rows = languageRows({ stats: parseLanguageStats(STATS), proof: languageProof(COMPILER_FILES, COMPILER_DETAILS) }, name);
  assert.deepEqual(rows.map((r) => [r.name, r.files, r.definitions, r.tier, r.grade, r.tools]), [
    ['Go', 34, 170, 'partial', null, ['Go type checker (built in)']],
    ['SQL', 4, 0, 'parsed', null, []],
    ['TypeScript', 3, 9, 'compiler', 'exact', ['scip-typescript']],
  ]);
  assert.ok(rows.every((r) => r.proofKnown));
});

// G1-01: a language a compiler read in one file of two hundred and sixty-eight is not "Exact / Ready".
const COVERAGE_TIERS = { result: { summary: 'resolved 115 of 117 references that name something this index defines (98.3%)', items: [], languages: [
  { language: 'go', name: 'Go', files: 34, definitions: 170, compiler_files: 34, compiler_share: 1, compiler_tool: 'go/types', tier: 'compiler' },
  { language: 'typescript', name: 'TypeScript', files: 100, definitions: 900, compiler_files: 93, compiler_share: 0.93, compiler_tool: 'scip-typescript', tier: 'partial' },
  { language: 'javascript', name: 'JavaScript', files: 268, definitions: 300, compiler_files: 1, compiler_share: 1 / 268, compiler_tool: 'scip-typescript', tier: 'partial' },
  { language: 'sql', name: 'sql', files: 4, definitions: 2, compiler_files: 0, compiler_share: 0, tier: 'parsed' },
] } };
const STATS_TIERS = 'Query returned 4 row(s):\n\n| language | files | definitions | relationships |\n|---|---|---|---|\n| go | 34 | 170 | 464 |\n| typescript | 110 | 900 | 16 |\n| javascript | 270 | 300 | 3 |\n| sql | 4 | 2 | 3 |\n';

test('languageRows: the tier is the measured share from the coverage table, and only a fully read language is Exact', () => {
  const rows = languageRows({ stats: parseLanguageStats(STATS_TIERS), proof: null, coverage: parseCoverage(COVERAGE_TIERS) }, name);
  const by = Object.fromEntries(rows.map((r) => [r.id, r]));
  assert.equal(by.javascript.tier, 'partial');
  assert.equal(by.javascript.grade, null);
  assert.equal(by.javascript.compiler, false);
  assert.equal(shortShare(by.javascript), '<1%');
  assert.equal(shareText(by.javascript), '1 of 268 files (under 1%)');
  assert.equal(by.typescript.tier, 'partial');
  assert.equal(shareText(by.typescript), '93 of 100 files (93%)');
  assert.equal(by.go.tier, 'compiler');
  assert.equal(by.go.grade, 'exact');
  assert.deepEqual(by.go.tools, ['Go type checker (built in)']);
  assert.equal(by.sql.tier, 'parsed');
});

test('languageRows: when the proof could not be read nothing is claimed about any language', () => {
  const rows = languageRows({ stats: parseLanguageStats(STATS), proof: null }, name);
  assert.deepEqual(rows.map((r) => [r.name, r.grade, r.compiler, r.proofKnown, r.tier]), [['Go', null, false, false, 'unknown'], ['SQL', null, false, false, 'unknown'], ['TypeScript', null, false, false, 'unknown']]);
});

test('languageRows: without the graph tool the coverage answer names the languages', () => {
  const cov = parseCoverage({ result: { items: [{ kind: 'language', name: 'Go', why: '170 definition(s) in 34 file(s); resolved 115 of 117 references that name something this index defines (98.3%), 2 ambiguous, 196 matched no definition here' }] } });
  const rows = languageRows({ stats: null, proof: null, coverage: cov }, name);
  assert.deepEqual(rows.map((r) => [r.name, r.files, r.definitions, r.grade]), [['Go', 34, 170, null]]);
});

// G1-02: a timed-out query never turns a language into "Parsed": the error reaches the screen, which shows it with Retry.
test('loadLanguages: a failed coverage call is thrown, not read as "no compiler"', async () => {
  const has = () => true;
  const call = (tool, args) => (tool === 'coverage'
    ? Promise.reject(new ApiError('query: context deadline exceeded', { tool, args, status: 200 }))
    : Promise.resolve({ text: STATS_TIERS }));
  await assert.rejects(loadLanguages(call, has), /deadline/);
});

test('loadLanguages: on an older server a failed proof query is thrown too', async () => {
  const has = () => true;
  const call = (tool, args) => {
    if (tool === 'coverage') return Promise.resolve({ result: { items: [] }, text: '' });
    if (/run_language_stats/.test(args.query)) return Promise.resolve({ text: STATS_TIERS });
    return Promise.reject(new ApiError('query: interrupted', { tool, args, status: 200 }));
  };
  await assert.rejects(loadLanguages(call, has), /interrupted/);
});

test('loadLanguages: with the coverage table the slow proof queries are not asked', async () => {
  const asked = [];
  const call = (tool, args) => { asked.push(tool + ':' + (args && args.query ? args.query.slice(0, 30) : '')); return Promise.resolve(tool === 'coverage' ? COVERAGE_TIERS : { text: STATS_TIERS }); };
  const rows = await loadLanguages(call, () => true);
  assert.equal(asked.length, 2);
  assert.equal(rows.find((r) => r.id === 'javascript').tier, 'partial');
});

test('loadLanguages: neither tool registered is Not available', async () => {
  await assert.rejects(loadLanguages(() => Promise.reject(new Error('no')), () => false), ToolNotRegisteredError);
});

// G1-19: language names as their makers write them.
test('languageName', () => {
  assert.deepEqual(['css', 'nginx', 'make', 'vue', 'bash', 'javascript', 'html', 'xyzlang'].map(languageName), ['CSS', 'NGINX', 'Makefile', 'Vue', 'Bash', 'JavaScript', 'HTML', 'Xyzlang']);
});
