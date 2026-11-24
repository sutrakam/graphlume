// Parser of the Agent activity screen. Samples are the `stats` answers of the public fixture workspace.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { parseStats, parseStatsText, formatMs, askedWords } from '../../../internal/studio/assets/screens/agents/parse.js';

const RESULT = { session_stats: {
  calls: 6, failures: 0, empty_answers: 3, estimated_result_tokens: 5019, result_bytes: 20064, duration_ms: 566.271, since: '2026-11-24T09:38:19Z', transport: 'studio',
  cited_files: { bytes: 24158, estimated_tokens: 6040, files: 16, meaning: 'size when indexed of the distinct indexed files the answers named' },
  tool_definitions: { estimated_tokens_per_request: 9478, profile: 'full', schema_bytes: 37856, tools: 31 },
  tools: [
    { calls: 2, duration_ms: 11.548, empty_answers: 2, estimated_result_tokens: 588, protocol_errors: 0, result_bytes: 2346, slowest_ms: 8.779, tool: 'deadcode', tool_errors: 0 },
    { calls: 2, duration_ms: 494.849, estimated_result_tokens: 1204, protocol_errors: 0, result_bytes: 4810, slowest_ms: 491.605, tool: 'hotspots', tool_errors: 1 },
    { calls: 1, duration_ms: 52.42, estimated_result_tokens: 2706, protocol_errors: 0, result_bytes: 10824, slowest_ms: 52.42, tool: 'blindspots', tool_errors: 0 },
  ],
} };

const TEXT = [
  '=== SYSTEM METADATA ===',
  'This session has made 3 tool call(s) before this one, 0 of which failed.',
  'note: This is usage, not a saving.',
  'session: transport=studio calls=3 failed=0 answer_bytes=14402 est_answer_tokens=3602 structured_bytes=17802 time_ms=552.8 since=2026-11-24T09:38:19Z',
  'tool_definitions: profile=full tools=31 schema_bytes=37856 est_tokens_per_request=9478',
  'usage: blindspots calls=1 failed=0 answer_bytes=10824 est_answer_tokens=2706 time_ms=52.4 slowest_ms=52.4',
  'usage: deadcode calls=1 failed=0 answer_bytes=1173 est_answer_tokens=294 time_ms=8.8 slowest_ms=8.8 empty=1 followed_up=0',
  'usage: hotspots calls=1 failed=0 answer_bytes=2405 est_answer_tokens=602 time_ms=491.6 slowest_ms=491.6',
  'cited_files: files=16 bytes=24158 est_tokens=6040',
].join('\n');

test('parseStats: structured answer, tools ordered by calls then name', () => {
  const s = parseStats({ result: RESULT, text: '' });
  assert.equal(s.calls, 6);
  assert.equal(s.failures, 0);
  assert.equal(s.answerTokens, 5019);
  assert.equal(s.since, '2026-11-24T09:38:19Z');
  assert.deepEqual(s.tools.map((t) => [t.tool, t.calls, t.failed]), [['deadcode', 2, 0], ['hotspots', 2, 1], ['blindspots', 1, 0]]);
  assert.equal(s.tools[0].answerTokens, 588);
  assert.equal(s.tools[1].slowestMs, 491.605);
  assert.deepEqual(s.definitions, { profile: 'full', tools: 31, tokensPerRequest: 9478 });
  assert.deepEqual([s.citedFiles.files, s.citedFiles.tokens], [16, 6040]);
});

test('parseStats: falls back to the text lines when there is no structured copy', () => {
  const s = parseStats({ text: TEXT });
  assert.equal(s.calls, 3);
  assert.equal(s.answerTokens, 3602);
  assert.deepEqual(s.tools.map((t) => [t.tool, t.calls, t.answerTokens, t.timeMs]), [['blindspots', 1, 2706, 52.4], ['deadcode', 1, 294, 8.8], ['hotspots', 1, 602, 491.6]]);
  assert.deepEqual(s.definitions, { profile: 'full', tools: 31, tokensPerRequest: 9478 });
  assert.equal(s.citedFiles.tokens, 6040);
  assert.deepEqual(s.notes, ['This is usage, not a saving.']);
});

test('parseStats: a fresh server has no tools; an unreadable answer is null', () => {
  const fresh = parseStats({ result: { session_stats: { calls: 0, failures: 0, since: '2026-11-24T09:38:19Z', tool_definitions: { profile: 'full', tools: 31, estimated_tokens_per_request: 9478 } } } });
  assert.deepEqual(fresh.tools, []);
  assert.equal(parseStats({ text: 'nothing useful' }), null);
  assert.equal(parseStats(null), null);
  assert.equal(parseStatsText(''), null);
});

test('formatMs', () => {
  assert.equal(formatMs(null), '–');
  assert.equal(formatMs(9.4), '9.4 ms');
  assert.equal(formatMs(491.605), '492 ms');
  assert.equal(formatMs(1234.5), '1,235 ms');
});

test('the What it asked column names the question each tool answers', () => {
  assert.equal(askedWords('callers'), 'Who calls this function?');
  assert.equal(askedWords('impact'), 'What breaks if I change this?');
  assert.equal(askedWords('a-tool-from-the-future'), 'a-tool-from-the-future');
});
