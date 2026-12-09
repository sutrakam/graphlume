import { test, expect, open, SYM } from '../fixtures/portal';

// PF1: a file page has a Source tab with numbered lines, each a link that
// marks the line; a symbol page links to the source at its definition.
const FILE = 'services/checkout-api/internal/api/json.go';

test('PF1: the Source tab shows numbered lines and marks the linked line', async ({ page }) => {
  test.skip(page.viewportSize()!.width !== 1440, 'behaviour does not depend on width');
  await open(page, `f/${FILE}?tab=source&line=3`);
  const rows = page.locator('#view .src .src-line');
  await expect(rows.first()).toBeVisible();
  await expect(page.locator('#view .src .src-line.on')).toHaveCount(1);
  await expect(page.locator('#L3')).toHaveClass(/on/);
  await expect(page.locator('#L3 .src-n')).toHaveText('3');
  await page.locator('#L5 .src-n').click();
  await expect(page.locator('#L5')).toHaveClass(/on/);
  await expect(page).toHaveURL(/line=5/);
});

test('PF1: a symbol page leads to the source at its definition', async ({ page }) => {
  test.skip(page.viewportSize()!.width !== 1440, 'behaviour does not depend on width');
  await open(page, `s/${SYM}`);
  const link = page.getByRole('link', { name: 'Read the source' });
  await expect(link).toBeVisible();
  await link.click();
  await expect(page.locator('#view .src .src-line').first()).toBeVisible();
  await expect(page.locator('#view .src .src-line.on')).toHaveCount(1);
});
