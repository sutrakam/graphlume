#!/usr/bin/env node
// npm run inventory:status            run the inventory tests, print pass / fail / unspecified per board
// npm run inventory:status:static     no run: only how many rows have an expected_effect, per board
// Options: --from <report.json>  summarise an earlier JSON report;  --strict  exit 1 if any row is unspecified;
//          --project <name>      Playwright project to run (default studio-1440)
// A row without expected_effect is `unspecified`. It is never counted as a pass.

import { spawnSync } from 'node:child_process';
import { createRequire } from 'node:module';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const require = createRequire(import.meta.url);
const { loadRows, unspecifiedReason, rowKind } = require('./rows.cjs');

const here = path.dirname(fileURLToPath(import.meta.url));
const studioRoot = path.resolve(here, '..');
const repoRoot = path.resolve(studioRoot, '..', '..');
const args = process.argv.slice(2);
const flag = (n) => args.includes(n);
const opt = (n, d) => (args.includes(n) ? args[args.indexOf(n) + 1] : d);

const isPulse = (process.env.STUDIO_TARGET || '').toLowerCase() === 'private';
const acceptance = path.resolve(process.env.STUDIO_ACCEPTANCE_DIR || path.join(os.homedir(), 'studio-acceptance'));
const outDir = isPulse ? path.join(acceptance, 'results') : path.join(studioRoot, '.out');
const csv = process.env.STUDIO_INVENTORY || path.join(repoRoot, 'docs', 'internal', 'studio-click-inventory.csv');

const boards = new Map(); // board -> {pass, hidden, nip, fail, unspecified, skipped, total}
// pass: a specified row's test passed. hidden: a hidden:<capability> row's absence check passed (also a pass).
// nip: not-in-product (a mock-only annotation), skipped and never counted as a pass.
const bump = (board, key) => {
  const b = boards.get(board) || { pass: 0, hidden: 0, nip: 0, fail: 0, unspecified: 0, skipped: 0, total: 0 };
  b[key]++;
  b.total++;
  boards.set(board, b);
};

function print(title) {
  const rows = [...boards.entries()].sort((a, b) => a[0].localeCompare(b[0]));
  const total = { pass: 0, hidden: 0, nip: 0, fail: 0, unspecified: 0, skipped: 0, total: 0 };
  const w = Math.max(5, ...rows.map(([n]) => n.length));
  const line = (name, b) => `${name.padEnd(w)}  ${String(b.pass).padStart(5)} ${String(b.hidden).padStart(6)} ${String(b.nip).padStart(14)} ${String(b.fail).padStart(5)} ${String(b.unspecified).padStart(11)} ${String(b.total).padStart(5)}`;
  console.log(`\n${title}`);
  console.log(`${'board'.padEnd(w)}  ${'pass'.padStart(5)} ${'hidden'.padStart(6)} ${'not-in-product'.padStart(14)} ${'fail'.padStart(5)} ${'unspecified'.padStart(11)} ${'total'.padStart(5)}`);
  for (const [name, b] of rows) {
    console.log(line(name, b));
    for (const k of Object.keys(total)) total[k] += b[k];
  }
  console.log(line('ALL', total));
  if (total.skipped) console.log(`(${total.skipped} specified rows were skipped by the runner)`);
  return total;
}

let total;
if (flag('--static')) {
  for (const r of loadRows(csv)) {
    const k = rowKind(r).kind;
    bump(r.board, unspecifiedReason(r) ? 'unspecified' : k === 'not-in-product' ? 'nip' : k === 'hidden' ? 'hidden' : 'pass');
  }
  total = print('Inventory (static): "pass" and "hidden" here mean specified, not yet run');
} else {
  let report = opt('--from');
  if (!report) {
    fs.mkdirSync(outDir, { recursive: true });
    report = path.join(outDir, `inventory-${process.pid}.json`); // one file per invocation: two runs never clobber each other
    const project = opt('--project', 'studio-1440');
    const run = spawnSync('npx', ['playwright', 'test', `--project=${project}`, 'inventory/', '--reporter=json'], {
      cwd: studioRoot,
      env: { ...process.env, PLAYWRIGHT_JSON_OUTPUT_NAME: report },
      stdio: ['ignore', 'ignore', 'inherit'],
    });
    if (!fs.existsSync(report)) {
      console.error('Playwright produced no report (exit ' + run.status + ').');
      process.exit(2);
    }
  }
  const data = JSON.parse(fs.readFileSync(report, 'utf8'));
  const rows = new Map(); // row id -> {board, state}
  const rank = { fail: 6, skipped: 5, unspecified: 4, nip: 3, hidden: 2, pass: 1 };
  const walk = (suite) => {
    for (const spec of suite.specs || []) {
      for (const t of spec.tests || []) {
        const ann = Object.fromEntries((t.annotations || []).map((a) => [a.type, a.description || '']));
        const id = ann.row || spec.title;
        const board = ann.board || suite.title || '?';
        let state;
        if ('unspecified' in ann) state = 'unspecified';
        else if ('not-in-product' in ann) state = 'nip';
        else if (t.status === 'expected' || t.status === 'flaky') state = 'hidden' in ann ? 'hidden' : 'pass';
        else if (t.status === 'skipped') state = 'skipped';
        else state = 'fail';
        const prev = rows.get(id);
        if (!prev || rank[state] > rank[prev.state]) rows.set(id, { board, state });
      }
    }
    for (const s of suite.suites || []) walk(s);
  };
  for (const s of data.suites || []) walk(s);
  for (const { board, state } of rows.values()) bump(board, state);
  total = print(`Inventory results (${path.relative(process.cwd(), report) || report})`);
}

if (total.fail > 0 || (flag('--strict') && total.unspecified > 0)) process.exit(1);
