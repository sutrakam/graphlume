// Visual diff of a Studio screen against its mock baseline (tests/studio/baseline/<Board>.png).
//
//   await expectMatchesBaseline(page, 'Home');
//   await expectMatchesBaseline(page, 'Graph', { mask: [page.getByRole('img', { name: 'Minimap' })], maxDiffPixelRatio: 0.04 });
//
// Uses Playwright's toHaveScreenshot, so the comparison, the diff image and the actual image land in
// the run's output folder (private for the private sandbox). Dynamic text is masked from visual/masks.json (selectors),
// plus any locators passed in. Tolerance is per screen, from visual/tolerances.json, or passed in.
// Skipped (with a reason) at any viewport other than 1440x960, and on the private sandbox target, whose data
// differs from the mock's and has no stored goldens.

import { Locator, Page, expect, test } from '@playwright/test';
import * as fs from 'fs';
import * as path from 'path';
import { IS_PRIVATE, STUDIO_ROOT } from '../fixtures/env';

interface Tolerance {
  maxDiffPixelRatio?: number;
  threshold?: number;
}

function readJson<T>(file: string): T {
  return JSON.parse(fs.readFileSync(path.join(STUDIO_ROOT, 'visual', file), 'utf8')) as T;
}

export function toleranceFor(board: string): Required<Tolerance> {
  const t = readJson<{ default: Required<Tolerance>; boards: Record<string, Tolerance> }>('tolerances.json');
  return { ...t.default, ...(t.boards[board] || {}) };
}

export function maskSelectorsFor(board: string): string[] {
  const m = readJson<{ default: string[]; boards: Record<string, string[]> }>('masks.json');
  return [...m.default, ...(m.boards[board] || [])];
}

export interface BaselineOptions extends Tolerance {
  /** Extra locators to mask (in addition to visual/masks.json). */
  mask?: Locator[];
  /** Compare only this element instead of the viewport (component crops: Rail, RailSlim, TopBar). */
  element?: Locator;
}

export async function expectMatchesBaseline(page: Page, board: string, options: BaselineOptions = {}): Promise<void> {
  const vp = page.viewportSize();
  test.skip(IS_PRIVATE, 'no visual baselines for the private sandbox: its data differs from the mock and nothing from it may be stored');
  test.skip(!vp || vp.width !== 1440 || vp.height !== 960, 'baselines are 1440x960');
  const tol = { ...toleranceFor(board), ...(options.maxDiffPixelRatio !== undefined ? { maxDiffPixelRatio: options.maxDiffPixelRatio } : {}), ...(options.threshold !== undefined ? { threshold: options.threshold } : {}) };
  const masks = [...maskSelectorsFor(board).map((s) => page.locator(s)), ...(options.mask || [])];
  const target = options.element ?? page;
  await expect(target).toHaveScreenshot(`${board}.png`, { mask: masks, maxDiffPixelRatio: tol.maxDiffPixelRatio, threshold: tol.threshold, animations: 'disabled', caret: 'hide' });
}
