// Parser of the Admin status strip: the /api/v1 discovery document of the server.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { parseServerInfo } from '../../../internal/studio/assets/screens/admin/parse.js';

test('parseServerInfo: the fixture server\'s /api/v1 document', () => {
  const i = parseServerInfo({ links: { call: '/api/v1/tools/{name}', openapi: '/api/v1/openapi.json', tools: '/api/v1/tools' }, name: 'GraphLume', profile: 'full', project: 'fixture-ws', version: 'dev' });
  assert.deepEqual(i, { name: 'GraphLume', project: 'fixture-ws', profile: 'full', version: 'dev', openapi: '/api/v1/openapi.json' });
});

test('parseServerInfo: only a same-origin path is kept as a link; junk gives null or empty fields', () => {
  assert.equal(parseServerInfo({ links: { openapi: 'https://elsewhere.example/openapi.json' } }).openapi, '');
  assert.equal(parseServerInfo({ links: { openapi: '//elsewhere.example/x' } }).openapi, '');
  assert.equal(parseServerInfo(null), null);
  assert.equal(parseServerInfo('x'), null);
  assert.equal(parseServerInfo({}).project, '');
});
