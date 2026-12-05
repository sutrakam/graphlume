// Target selection, paths and the private sandbox safety guards (plan section 9.0).
//
// STUDIO_TARGET
//   synthetic (default)  the public fixture workspace, output in tests/studio/.out/<run id>
//   private                the disposable the private sandbox, output ONLY in <acceptance>/results
//   selftest             the harness self-test page; no GraphLume binary needed
//
// Nothing in this file reads, opens or lists a project. It only decides paths and
// refuses unsafe ones.

import * as fs from 'fs';
import * as os from 'os';
import * as path from 'path';

export const STUDIO_ROOT = path.resolve(__dirname, '..');
export const REPO_ROOT = path.resolve(STUDIO_ROOT, '..', '..');

export type Target = 'synthetic' | 'private' | 'selftest';

export const TARGET: Target = ((): Target => {
  const t = (process.env.STUDIO_TARGET || 'synthetic').toLowerCase();
  if (t !== 'synthetic' && t !== 'private' && t !== 'selftest') {
    throw new Error(`STUDIO_TARGET must be synthetic, private or selftest (got "${t}")`);
  }
  return t;
})();

export const IS_PRIVATE = TARGET === 'private';

/** Private folder outside the repository. Override with STUDIO_ACCEPTANCE_DIR. */
export const ACCEPTANCE_DIR = path.resolve(
  process.env.STUDIO_ACCEPTANCE_DIR || path.join(os.homedir(), 'studio-acceptance'),
);
export const RESULTS_DIR = path.join(ACCEPTANCE_DIR, 'results');
export const PRIVATE_SANDBOX = path.join(ACCEPTANCE_DIR, 'sandbox');
export const MOCK_RENDER_DIR = path.resolve(
  process.env.STUDIO_MOCK_DIR || path.join(ACCEPTANCE_DIR, 'mock-render'),
);

/**
 * One id per Playwright run. The config is loaded first in the runner process, which sets STUDIO_RUN_ID before it starts
 * the workers; the workers load the same config and inherit the value. Two runs at the same time (or a run and a
 * selftest) therefore never share a folder.
 */
export const RUN_ID: string = (() => {
  if (!process.env.STUDIO_RUN_ID) process.env.STUDIO_RUN_ID = `${Date.now().toString(36)}-${process.pid}`;
  return process.env.STUDIO_RUN_ID;
})();

/** Shared, read-mostly cache (fonts for the baselines). Never holds results. */
export const CACHE_DIR = path.join(STUDIO_ROOT, '.out');

/**
 * Where every artefact of this run goes: results, traces, screenshots, logs, copied workspaces.
 * Synthetic: tests/studio/.out/<run id>/ (or STUDIO_OUT_DIR). the private sandbox: the private results folder (one worker, one run).
 */
export const OUT_DIR = IS_PRIVATE ? RESULTS_DIR : path.resolve(process.env.STUDIO_OUT_DIR || path.join(CACHE_DIR, RUN_ID));
export const BASELINE_DIR = path.join(STUDIO_ROOT, 'baseline');
export const SELFTEST_DIR = path.join(STUDIO_ROOT, 'selftest');

function real(p: string): string {
  try {
    return fs.realpathSync(p);
  } catch {
    return path.resolve(p);
  }
}

function isInside(child: string, parent: string): boolean {
  const rel = path.relative(parent, child);
  return rel === '' || (!rel.startsWith('..') && !path.isAbsolute(rel));
}

/** Refuses any path that is, or lies inside, a folder called ENHANCEMENT (the real private checkout). */
export function assertNotRealPulse(p: string, what: string): void {
  const inProtected = (c: string): boolean => c.split(path.sep).some((seg) => seg.toUpperCase() === 'ENHANCEMENT');
  const fail = (): never => {
    throw new Error(
      `SAFETY: ${what} resolves into a protected folder (ENHANCEMENT). ` +
        'Studio tests never touch the real private checkout. Use the sandbox copy.',
    );
  };
  // Decide on the spelled path first, so the protected folder is never even stat'ed.
  if (inProtected(path.resolve(p))) fail();
  if (inProtected(real(p))) fail(); // a symlink that points into it
}

/** Sandbox-derived output must stay outside the GraphLume repository. */
export function assertPrivateOut(p: string): void {
  const r = real(p);
  if (isInside(r, REPO_ROOT)) {
    throw new Error(`SAFETY: output folder ${r} is inside the repository; the private sandbox output must stay private.`);
  }
}

export function projectDir(): string {
  if (TARGET === 'selftest') return SELFTEST_DIR;
  const fromEnv = process.env.STUDIO_PROJECT;
  const dir = path.resolve(
    fromEnv || (IS_PRIVATE ? PRIVATE_SANDBOX : path.join(REPO_ROOT, 'tests', 'testdata', 'payments-platform', 'workspace')),
  );
  assertNotRealPulse(dir, 'STUDIO_PROJECT');
  if (IS_PRIVATE) {
    if (!isInside(real(dir), real(ACCEPTANCE_DIR))) {
      throw new Error(`SAFETY: with STUDIO_TARGET=private the project must be inside ${ACCEPTANCE_DIR} (the sandbox).`);
    }
    assertPrivateOut(OUT_DIR);
  }
  return dir;
}

/** GraphLume binary: GRAPHLUME_BIN, else <repo>/graphlume, else PATH. */
export function graphlumeBin(): string {
  if (process.env.GRAPHLUME_BIN) return path.resolve(process.env.GRAPHLUME_BIN);
  const local = path.join(REPO_ROOT, 'graphlume');
  if (fs.existsSync(local)) return local;
  const acc = path.join(ACCEPTANCE_DIR, 'graphlume');
  if (IS_PRIVATE && fs.existsSync(acc)) return acc;
  return 'graphlume';
}

/**
 * The sandbox index is built by a background process. Refuse to start against it while the
 * log says progress is still being reported. Override with STUDIO_SKIP_INDEX_CHECK=1.
 */
export function assertIndexFinished(): void {
  if (!IS_PRIVATE || process.env.STUDIO_SKIP_INDEX_CHECK) return;
  const log = path.join(ACCEPTANCE_DIR, 'index.log');
  if (!fs.existsSync(log)) return;
  const st = fs.statSync(log);
  const tail = fs.readFileSync(log, 'utf8').trimEnd().split('\n').slice(-3).join('\n');
  const progressing = /progress=(\d+)%/.exec(tail);
  const fresh = Date.now() - st.mtimeMs < 120_000;
  if (progressing && Number(progressing[1]) < 100 && fresh) {
    throw new Error('The the private sandbox index is still being built (see index.log). Wait for it to finish.');
  }
}

export const ensureDir = (d: string): string => {
  fs.mkdirSync(d, { recursive: true });
  return d;
};
