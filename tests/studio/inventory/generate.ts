// One test per row of the click inventory, in the fixed shape of plan 9.2:
//   1 arrange   open the starting route; wait until settled
//   2 locate    by role and accessible name (a miss is an accessibility defect)
//   3 act       a human-style click
//   4 assert    route, heading, focus on the heading; no console errors, no failed requests (the `page` fixture)
//   5 state     aria-selected / aria-pressed / aria-checked, URL parameters, panels shown and gone
//   6 history   Back returns to the previous view exactly; Forward restores the new one
//
// Rows without expected_effect are reported as `unspecified`: the test is skipped with an
// `unspecified` annotation and counted separately by `npm run inventory:status`. They never pass.

import { Page, expect, test as plain } from '@playwright/test';
import { test } from '../fixtures';
import { clickByRole, findControl, humanClick, humanKey, byRoleName } from '../helpers/human';
import { captureView, currentHash, expectBackForward, expectFocusOnHeading } from '../helpers/navigation';
import { waitForSettled } from '../helpers/settle';
import { arrangeFor } from './boards';
import { Effect, parseEffect, parseRoleName, splitHash, toName } from './effect';
// eslint-disable-next-line @typescript-eslint/no-var-requires
const { loadRows, unspecifiedReason, rowKind } = require('./rows.cjs') as typeof import('./rows.cjs');
type InventoryRow = import('./rows.cjs').InventoryRow;

type Role = Parameters<Page['getByRole']>[0];

async function arrange(page: Page, spec: string): Promise<void> {
  for (const step of spec.split(';').map((s) => s.trim()).filter(Boolean)) {
    const i = step.indexOf('=');
    const verb = step.slice(0, i);
    const arg = step.slice(i + 1);
    if (verb === 'goto') {
      await page.goto('/' + arg);
      await waitForSettled(page);
    } else if (verb === 'type') {
      await page.keyboard.type(arg, { delay: 30 });
      await waitForSettled(page);
    } else if (verb === 'press') {
      await humanKey(page, arg);
      await waitForSettled(page);
    } else if (verb === 'click') {
      const { role, name } = parseRoleName(arg);
      await clickByRole(page, role as Role, name);
      await waitForSettled(page);
    } else {
      throw new Error(`unknown arrange step "${verb}"`);
    }
  }
}

async function assertEffect(page: Page, row: InventoryRow, effect: Effect, control: ReturnType<typeof byRoleName>, startHash: string): Promise<void> {
  const hash = await currentHash(page);
  const now = splitHash(hash);

  const route = effect.get('route');
  if (route !== undefined) {
    const want = splitHash(route);
    expect(now.path, `route after clicking ${row.id}`).toBe(want.path);
    for (const [k, v] of want.params) expect(now.params.get(k), `query parameter ${k}`).toBe(v);
  }
  const exact = effect.get('route-exact');
  if (exact !== undefined) expect(hash, 'full hash').toBe(exact);
  if (!effect.navigates) expect(splitHash(hash).path, 'route should not change').toBe(splitHash(startHash).path);
  for (const [k, v] of effect.params()) expect(now.params.get(k), `query parameter ${k}`).toBe(v);

  const heading = effect.get('heading');
  if (heading !== undefined) {
    await expect(page.getByRole('heading', { name: toName(heading) }).first(), `heading "${heading}" is shown`).toBeVisible();
  }
  const focus = effect.get('focus') ?? (effect.navigates && heading !== undefined ? 'heading' : 'none');
  if (focus === 'heading') await expectFocusOnHeading(page, heading !== undefined ? toName(heading) : undefined);
  else if (focus !== 'none') {
    const { role, name } = parseRoleName(focus);
    await expect(byRoleName(page, role as Role, name), `focus on ${focus}`).toBeFocused();
  }

  for (const [attr, key] of [['aria-selected', 'selected'], ['aria-pressed', 'pressed'], ['aria-checked', 'checked'], ['aria-current', 'current']] as const) {
    const want = effect.get(key);
    if (want === undefined) continue;
    let got = await control.first().getAttribute(attr);
    if (key === 'checked' && got === null) got = String(await control.first().isChecked());
    if (key === 'current') {
      const set = got !== null && got !== 'false';
      expect(set, `aria-current of ${row.id}`).toBe(want === 'true');
    } else {
      expect(got ?? 'false', `${attr} of ${row.id}`).toBe(want);
    }
  }

  for (const spec of effect.all('visible')) {
    const { role, name } = parseRoleName(spec);
    await expect(byRoleName(page, role as Role, name).first(), `${spec} visible`).toBeVisible();
  }
  for (const spec of effect.all('hidden')) {
    const { role, name } = parseRoleName(spec);
    await expect(byRoleName(page, role as Role, name), `${spec} gone`).toHaveCount(0);
  }
  const dialog = effect.get('dialog');
  if (dialog === 'closed') await expect(page.getByRole('dialog')).toHaveCount(0);
  else if (dialog !== undefined) await expect(page.getByRole('dialog', { name: toName(dialog) })).toBeVisible();
}

const PHASES = ['structure', 'store', 'events', 'compare', 'identity'];

/**
 * A control hidden while a capability is off: the server must report that capability off (so the premise is checked,
 * not assumed), and the control must be absent. Names that are not a server capability (a configured estate, a tour
 * list) are conditions of the data; for those only the absence is asserted.
 */
export async function runHidden(page: Page, row: InventoryRow, capability: string): Promise<void> {
  const name = toName(row.accessibleName || row.label);
  const within = row.within ? (() => { const w = parseRoleName(row.within); return { role: w.role as Role, name: w.name }; })() : undefined;
  await arrange(page, arrangeFor(row.board, row.arrange));
  const caps = await page.evaluate(async () => (await fetch('/api/v1/studio/capabilities', { headers: { Accept: 'application/json' } })).json());
  if (capability === 'writes') expect(caps.writes, 'writes are reported off').toBeFalsy();
  else if (PHASES.includes(capability)) expect(caps.phases && caps.phases[capability], `backend phase ${capability} is reported off`).toBeFalsy();
  else if (capability.startsWith('tool:')) expect(caps.tools, `tool ${capability.slice(5)} is not registered`).not.toContain(capability.slice(5));
  await expect(byRoleName(page, row.role as Role, name, { within }), `${row.id} is hidden while ${capability} is off`).toHaveCount(0);
}

export async function runRow(page: Page, row: InventoryRow): Promise<void> {
  const effect = parseEffect(row.expectedEffect);
  const name = toName(row.accessibleName || row.label);
  const within = row.within ? (() => { const w = parseRoleName(row.within); return { role: w.role as Role, name: w.name }; })() : undefined;

  // 1 arrange
  await arrange(page, arrangeFor(row.board, row.arrange));
  const startHash = await currentHash(page);
  const before = await captureView(page);

  // 2 locate
  const control = await findControl(page, row.role as Role, name, { within });

  // a link out of the app (an API document) is asserted by its address, not followed
  const href = effect.get('href');
  if (href !== undefined) {
    await expect(control, `${row.id} links to ${href}`).toHaveAttribute('href', href);
    return;
  }

  // a control shown disabled is asserted, never clicked
  if (effect.get('disabled') !== undefined) {
    await expect(control, `${row.id} is shown`).toBeVisible();
    await expect(control, `${row.id} is disabled`).toBeDisabled();
    return;
  }

  // 3 act
  await humanClick(page, control);
  await waitForSettled(page);

  // 4 to 5 assert
  await assertEffect(page, row, effect, byRoleName(page, row.role as Role, name, { within }), startHash);

  // 6 history (not for Back and Forward themselves: they are the history)
  const after = await captureView(page);
  if (after.hash !== before.hash && effect.get('nohistory') === undefined) await expectBackForward(page, before, after);
}

export interface InventoryOptions {
  csv: string;
  /** Limit to some boards (selftest, or one screen at a time with STUDIO_BOARD=Home,Graph). */
  boards?: string[];
}

export function defineInventoryTests(opts: InventoryOptions): void {
  const only = opts.boards ?? (process.env.STUDIO_BOARD ? process.env.STUDIO_BOARD.split(',').map((s) => s.trim()) : undefined);
  const rows = loadRows(opts.csv).filter((r) => !only || only.includes(r.board));
  const byBoard = new Map<string, InventoryRow[]>();
  for (const r of rows) byBoard.set(r.board, [...(byBoard.get(r.board) || []), r]);

  for (const [board, list] of byBoard) {
    test.describe(`inventory ${board}`, () => {
      for (const row of list) {
        const title = `${row.id} ${row.kind} "${row.label.replace(/\s+/g, ' ').slice(0, 60)}"`;
        const annotation = [
          { type: 'board', description: board },
          { type: 'row', description: row.id },
        ];
        const why = unspecifiedReason(row);
        const k = rowKind(row);
        if (k.kind === 'not-in-product') {
          plain(title, { annotation: [...annotation, { type: 'not-in-product', description: k.reason }] }, async () => {
            plain.skip(true, `not in the product: ${k.reason}`);
          });
        } else if (k.kind === 'hidden') {
          test(title, { annotation: [...annotation, { type: 'hidden', description: k.capability + (k.reason ? ': ' + k.reason : '') }] }, async ({ page }) => {
            await runHidden(page, row, k.capability);
          });
        } else if (why) {
          // Plain Playwright `test`, not the fixtures one: its baseURL override would start the server,
          // and a row that cannot be tested yet must not need one.
          plain(title, { annotation: [...annotation, { type: 'unspecified', description: why }] }, async () => {
            plain.skip(true, `unspecified: ${why}`);
          });
        } else {
          test(title, { annotation }, async ({ page }) => {
            await runRow(page, row);
          });
        }
      }
    });
  }
}
