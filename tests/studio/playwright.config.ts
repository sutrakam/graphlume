import { defineConfig } from '@playwright/test';
import * as path from 'path';
import * as fs from 'fs';
import { BASELINE_DIR, CACHE_DIR, IS_PRIVATE, OUT_DIR, assertPrivateOut, projectDir } from './fixtures/env';

// Safety: with STUDIO_TARGET=private every artefact (results, traces, screenshots, logs) goes to the
// private results folder; fail before anything runs if that folder is inside the repository, or the
// project is not the sandbox.
if (IS_PRIVATE) {
  assertPrivateOut(OUT_DIR);
  projectDir();
}

// Remember where this run writes (best effort; the workers load this file too and write the same line).
if (!IS_PRIVATE) {
  try {
    fs.mkdirSync(CACHE_DIR, { recursive: true });
    fs.writeFileSync(path.join(CACHE_DIR, 'LATEST'), OUT_DIR + '\n');
  } catch { /* a read-only checkout still runs */ }
}

const studioSpecs = ['specs/**/*.spec.ts', 'inventory/**/*.spec.ts'];

export default defineConfig({
  testDir: '.',
  testIgnore: ['node_modules/**', 'unit/**'],
  outputDir: path.join(OUT_DIR, 'test-results'),
  // Baselines are the committed mock renders. A test run never rewrites them: use `npm run baselines`.
  snapshotPathTemplate: path.join(BASELINE_DIR, '{arg}{ext}'),
  updateSnapshots: 'none',
  expect: { toHaveScreenshot: { animations: 'disabled', caret: 'hide', scale: 'css' } },
  timeout: 60_000,
  retries: 1, // the trace is kept on the first retry
  workers: IS_PRIVATE ? 1 : undefined,
  reporter: [
    ['list'],
    ['json', { outputFile: path.join(OUT_DIR, 'results.json') }],
    ['html', { open: 'never', outputFolder: path.join(OUT_DIR, 'report') }],
  ],
  use: {
    browserName: 'chromium',
    trace: 'on-first-retry',
    screenshot: 'only-on-failure',
    deviceScaleFactor: 1,
    colorScheme: 'light',
    reducedMotion: 'reduce',
    timezoneId: 'UTC',
    locale: 'en-US',
  },
  projects: [
    { name: 'studio-1280', testMatch: studioSpecs, use: { viewport: { width: 1280, height: 800 } } },
    { name: 'studio-1440', testMatch: studioSpecs, use: { viewport: { width: 1440, height: 960 } } },
    // Proves the harness itself on a static page. No GraphLume binary needed.
    { name: 'selftest', testMatch: ['selftest/**/*.spec.ts'], use: { viewport: { width: 1440, height: 960 } } },
    // Renders the mock boards into baseline/. Run with `npm run baselines`.
    { name: 'baselines', testMatch: ['visual/baselines.spec.ts'], workers: 1, retries: 0, use: { viewport: { width: 1440, height: 960 } } },
  ],
});
