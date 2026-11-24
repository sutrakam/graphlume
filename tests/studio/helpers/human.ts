// Human-style interaction. Controls are found by role and accessible name only (never by CSS
// class or test id): if a control cannot be found that way, the screen has an accessibility defect
// and the test fails for that reason (plan 9.2, step 2).

import type { Locator, Page } from '@playwright/test';

type Role = Parameters<Page['getByRole']>[0];

// Deterministic jitter so a run can be replayed: STUDIO_SEED=<int>.
let seed = Number(process.env.STUDIO_SEED || 20260101) >>> 0;
function rnd(): number {
  seed = (seed + 0x6d2b79f5) >>> 0;
  let t = seed;
  t = Math.imul(t ^ (t >>> 15), t | 1);
  t ^= t + Math.imul(t ^ (t >>> 7), t | 61);
  return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
}
const between = (lo: number, hi: number): number => Math.round(lo + rnd() * (hi - lo));

export interface FindOptions {
  /** Landmark or dialog name the control must be inside, e.g. "Main navigation". */
  within?: { role: Role; name: string | RegExp };
  /** Exact match of the accessible name (default true for strings). */
  exact?: boolean;
  /** Extra role options such as level, checked, pressed, selected. */
  state?: { level?: number; checked?: boolean; pressed?: boolean; selected?: boolean; expanded?: boolean };
}

/** Locator by role and accessible name. */
export function byRoleName(page: Page, role: Role, name: string | RegExp, options: FindOptions = {}): Locator {
  // a landmark named '' is found by its role alone (a page has one banner and one main)
  const root: Page | Locator = options.within
    ? options.within.name === '' ? page.getByRole(options.within.role) : page.getByRole(options.within.role, { name: options.within.name })
    : page;
  return root.getByRole(role, { name, exact: options.exact ?? typeof name === 'string', ...options.state });
}

/**
 * Finds exactly one control or fails with an accessibility-defect message. Ambiguity is also a
 * defect: two controls with the same role and name cannot be told apart by a screen reader user.
 */
export async function findControl(page: Page, role: Role, name: string | RegExp, options: FindOptions = {}): Promise<Locator> {
  const loc = byRoleName(page, role, name, options);
  const n = await loc.count();
  const label = `${String(role)} "${String(name)}"${options.within ? ` in ${String(options.within.role)} "${String(options.within.name)}"` : ''}`;
  if (n === 0) throw new Error(`Accessibility defect: no ${label} found by role and accessible name.`);
  if (n > 1) throw new Error(`Accessibility defect: ${n} controls match ${label}; accessible names must be unique within a landmark.`);
  return loc;
}

/** Moves the mouse along a short path to the element, pauses a little, then clicks. */
export async function humanClick(page: Page, target: Locator, options: { delay?: number } = {}): Promise<void> {
  await target.scrollIntoViewIfNeeded();
  const box = await target.boundingBox();
  if (!box) throw new Error('Cannot click: element has no box (hidden?)');
  const x = box.x + box.width * (0.35 + rnd() * 0.3);
  const y = box.y + box.height * (0.35 + rnd() * 0.3);
  await page.mouse.move(x, y, { steps: between(6, 12) });
  await page.waitForTimeout(between(40, 140));
  await target.click({ position: { x: x - box.x, y: y - box.y }, delay: options.delay ?? between(35, 90) });
}

/** Finds by role and name, then humanClick. */
export async function clickByRole(page: Page, role: Role, name: string | RegExp, options: FindOptions = {}): Promise<Locator> {
  const loc = await findControl(page, role, name, options);
  await humanClick(page, loc);
  return loc;
}

/** Clicks the field, then types with a per-key delay (30 to 110 ms). */
export async function humanType(page: Page, field: Locator, text: string, options: { clear?: boolean } = {}): Promise<void> {
  await humanClick(page, field);
  if (options.clear) {
    await page.keyboard.press(process.platform === 'darwin' ? 'Meta+a' : 'Control+a');
    await page.keyboard.press('Backspace');
  }
  for (const ch of text) {
    await page.keyboard.type(ch, { delay: between(30, 110) });
  }
}

export async function typeByRole(page: Page, role: Role, name: string | RegExp, text: string, options: FindOptions & { clear?: boolean } = {}): Promise<Locator> {
  const loc = await findControl(page, role, name, options);
  await humanType(page, loc, text, { clear: options.clear });
  return loc;
}

/** A key press with a small pause before it, like a person. */
export async function humanKey(page: Page, key: string): Promise<void> {
  await page.waitForTimeout(between(30, 90));
  await page.keyboard.press(key);
}
