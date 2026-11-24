// Independent oracles for the private sandbox acceptance (plan 9.0). A read check is only as good as what it
// is compared with; these helpers give a second source: git, the OpenAPI files, govulncheck.
//
// SKELETON. Each helper is safe by construction:
//  - runs only inside a project folder that passed assertNotRealPulse, never in the real checkout;
//  - uses execFile with an argument list (no shell) and a read-only git subcommand allow-list;
//  - returns data to the caller; diffs print counts and tool names, never source text.

import { execFile } from 'child_process';
import * as fs from 'fs';
import * as path from 'path';
import { promisify } from 'util';
import { IS_PRIVATE, assertNotRealPulse } from '../fixtures/env';

const run = promisify(execFile);

const READ_ONLY_GIT = new Set(['ls-files', 'shortlog', 'log', 'rev-parse', 'rev-list', 'show', 'cat-file', 'diff', 'blame', 'count-objects', 'ls-tree']);

export async function git(projectDir: string, args: string[]): Promise<string> {
  assertNotRealPulse(projectDir, 'oracle git cwd');
  if (!READ_ONLY_GIT.has(args[0])) throw new Error(`oracle: git ${args[0]} is not on the read-only allow-list`);
  const { stdout } = await run('git', ['-C', projectDir, ...args], { maxBuffer: 256 * 1024 * 1024 });
  return stdout;
}

/** Tracked files per top-level or nested folder, via `git ls-files` (folders-and-modules oracle). */
export async function fileCountsByFolder(projectDir: string, depth = 1): Promise<Map<string, number>> {
  const files = (await git(projectDir, ['ls-files', '-z'])).split('\0').filter(Boolean);
  const m = new Map<string, number>();
  for (const f of files) {
    const key = f.split('/').slice(0, depth).join('/');
    m.set(key, (m.get(key) || 0) + 1);
  }
  return m;
}

/** Commit authors per folder, via `git shortlog -sne` (people-and-tests oracle). */
export async function authorsByFolder(projectDir: string, folder: string): Promise<Array<{ commits: number; author: string }>> {
  const out = await git(projectDir, ['shortlog', '-sne', 'HEAD', '--', folder]);
  return out
    .split('\n')
    .map((l) => /^\s*(\d+)\s+(.*)$/.exec(l))
    .filter((m): m is RegExpExecArray => !!m)
    .map((m) => ({ commits: Number(m[1]), author: m[2] }));
}

/**
 * Routes declared in OpenAPI files (routes-and-data oracle). Dependency-free: JSON is parsed, YAML
 * is scanned for the entries under `paths:` and the HTTP verbs under each. Good enough for
 * comparing route sets; not a YAML parser.
 */
export function openApiRoutes(file: string): Array<{ method: string; path: string }> {
  const src = fs.readFileSync(file, 'utf8');
  const verbs = ['get', 'put', 'post', 'delete', 'patch', 'head', 'options'];
  const routes: Array<{ method: string; path: string }> = [];
  if (file.endsWith('.json')) {
    const doc = JSON.parse(src) as { paths?: Record<string, Record<string, unknown>> };
    for (const [p, item] of Object.entries(doc.paths || {})) {
      for (const v of verbs) if (item && v in item) routes.push({ method: v.toUpperCase(), path: p });
    }
    return routes;
  }
  let inPaths = false;
  let cur: string | undefined;
  for (const line of src.split('\n')) {
    if (/^paths:\s*$/.test(line)) {
      inPaths = true;
      continue;
    }
    if (inPaths && /^\S/.test(line) && !/^\s*#/.test(line)) inPaths = false;
    if (!inPaths) continue;
    const p = /^ {2}(['"]?)(\/[^'":]*)\1:\s*$/.exec(line);
    if (p) {
      cur = p[2];
      continue;
    }
    const m = /^ {4}(get|put|post|delete|patch|head|options):\s*$/.exec(line);
    if (m && cur) routes.push({ method: m[1].toUpperCase(), path: cur });
  }
  return routes;
}

export function openApiRoutesInDir(dir: string): Array<{ method: string; path: string; file: string }> {
  assertNotRealPulse(dir, 'OpenAPI folder');
  const out: Array<{ method: string; path: string; file: string }> = [];
  for (const f of fs.readdirSync(dir)) {
    if (!/\.(ya?ml|json)$/.test(f)) continue;
    for (const r of openApiRoutes(path.join(dir, f))) out.push({ ...r, file: f });
  }
  return out;
}

/** Reachable Go advisories via govulncheck (dependencies-and-security oracle). Needs govulncheck on PATH. */
export async function govulncheckFindings(goModuleDir: string): Promise<Array<{ osv: string; reachable: boolean }>> {
  assertNotRealPulse(goModuleDir, 'govulncheck cwd');
  const { stdout } = await run('govulncheck', ['-json', './...'], { cwd: goModuleDir, maxBuffer: 256 * 1024 * 1024 }).catch((e) => ({ stdout: String(e.stdout || '') }));
  const found = new Map<string, boolean>();
  // The output is a stream of concatenated JSON objects.
  for (const chunk of stdout.split(/\n(?=\{)/)) {
    try {
      const o = JSON.parse(chunk) as { finding?: { osv: string; trace?: Array<{ function?: string }> } };
      if (o.finding) found.set(o.finding.osv, (found.get(o.finding.osv) || false) || !!o.finding.trace?.some((t) => t.function));
    } catch {
      /* partial chunk */
    }
  }
  return [...found].map(([osv, reachable]) => ({ osv, reachable }));
}

export interface SetDiff {
  missing: string[];
  extra: string[];
}

/** Compares what the screen shows with an oracle set. */
export function diffSets(screen: Iterable<string>, oracle: Iterable<string>): SetDiff {
  const s = new Set(screen);
  const o = new Set(oracle);
  return { missing: [...o].filter((x) => !s.has(x)), extra: [...s].filter((x) => !o.has(x)) };
}

export type Classification = 'tool-gap' | 'spec-drift' | 'explained-other';

/**
 * Every difference must be classified (plan 9.0: "never ignored"). `explained` maps an item to its
 * class and reason. Returns the unexplained items; the test should fail when it is not empty.
 * The message prints counts only on the private sandbox.
 */
export function unexplained(diff: SetDiff, explained: Map<string, { cls: Classification; reason: string }>, label: string): string[] {
  const all = [...diff.missing.map((x) => `missing:${x}`), ...diff.extra.map((x) => `extra:${x}`)];
  const left = all.filter((x) => !explained.has(x.slice(x.indexOf(':') + 1)));
  if (left.length) {
    const shown = IS_PRIVATE ? `${left.length} unexplained` : left.slice(0, 10).join(', ');
    // eslint-disable-next-line no-console
    console.error(`oracle ${label}: ${diff.missing.length} missing, ${diff.extra.length} extra, ${left.length} unexplained (${shown})`);
  }
  return left;
}
