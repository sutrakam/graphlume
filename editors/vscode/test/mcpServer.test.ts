import assert from 'node:assert/strict';
import { test } from 'node:test';

import { serveCommandFor } from '../src/core/mcpServer';

test('the serve command is the binary, the project flag and serve', () => {
  assert.deepEqual(serveCommandFor('/usr/local/bin/graphlume', '/work/repo'), {
    command: '/usr/local/bin/graphlume',
    args: ['--project=/work/repo', 'serve'],
    cwd: '/work/repo',
  });
});

test('a project path that looks like a flag stays the value of --project', () => {
  assert.equal(serveCommandFor('graphlume', '--json').args[0], '--project=--json');
});
