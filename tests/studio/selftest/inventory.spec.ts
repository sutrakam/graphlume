// Proves the inventory generator on the self-test app: rows with an expected_effect become real tests
// that run the plan 9.2 shape; rows without one are reported as unspecified, never passed.

import { expect, test } from '../fixtures';
import { SELFTEST_DIR } from '../fixtures/env';
import { defineInventoryTests, runRow } from '../inventory/generate';
import * as path from 'path';
// eslint-disable-next-line @typescript-eslint/no-var-requires
const { loadRows, unspecifiedReason } = require('../inventory/rows.cjs') as typeof import('../inventory/rows.cjs');

test.use({ staticRoot: SELFTEST_DIR });

defineInventoryTests({ csv: path.join(SELFTEST_DIR, 'inventory.csv') });

test.describe('generator rules', () => {
  test('rows without expected_effect, or with a template label, are unspecified', () => {
    const rows = loadRows(path.join(SELFTEST_DIR, 'inventory.csv'));
    const reasons = Object.fromEntries(rows.map((r) => [r.id, unspecifiedReason(r)]));
    expect(reasons['ST-01']).toBe('');
    expect(reasons['ST-06']).toMatch(/no expected_effect/);
    expect(reasons['ST-07']).toMatch(/template placeholder/);
  });

  test('the real inventory parses: 416 rows', () => {
    const rows = loadRows(path.join(SELFTEST_DIR, '..', '..', '..', 'docs', 'internal', 'studio-click-inventory.csv'));
    expect(rows.length).toBe(416);
  });

  test('a row whose effect is wrong fails; a control that does not exist fails as an accessibility defect', async ({ page, diag }) => {
    const [wrongRoute, missing] = loadRows(path.join(SELFTEST_DIR, 'bad-effect.csv'));
    await expect(runRow(page, wrongRoute)).rejects.toThrow(/route after clicking BAD-01/);
    await expect(runRow(page, missing)).rejects.toThrow(/Accessibility defect: no link "No such control"/);
    await diag.clear();
  });
});
