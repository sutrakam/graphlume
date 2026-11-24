// Entry for `node --test tests/studio/unit`. Node 22 resolves a directory argument as a module,
// so this file loads every unit test. (Node 20 and `node --test tests/studio/unit/*.test.js` find the files directly.)
// Add a line here for every new <name>.test.js: the last test in this file fails when one is missing.
import './h.test.js';
import './router.test.js';
import './format.test.js';
import './api.test.js';
import './search.test.js';
import './overview.test.js';
import './settings.test.js';
import './palette.test.js';
import './folders.test.js';
import './navigation.test.js';
import './pack.test.js';
import './refactor.test.js';
import './prs.test.js';
import './symbol.test.js';
import './data.test.js';
import './rules.test.js';
import './services.test.js';
import './deps.test.js';
import './people.test.js';
import './health.test.js';
import './agents.test.js';
import './admin.test.js';
import './tour.test.js';

// graph.test.js belongs to a screen that may still be arriving: load it when it is there.
import { existsSync } from 'node:fs';
if (existsSync(new URL('./graph.test.js', import.meta.url))) await import('./graph.test.js');

import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readdirSync, readFileSync } from 'node:fs';

test('index.js imports every unit test file in this folder', () => {
  const here = new URL('.', import.meta.url);
  const me = readFileSync(new URL('./index.js', import.meta.url), 'utf8');
  const missing = readdirSync(here).filter((f) => f.endsWith('.test.js') && !me.includes("'./" + f + "'"));
  assert.deepEqual(missing, []);
});
