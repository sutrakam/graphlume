import { test, expect, open } from '../fixtures/portal';
import { answer } from '../fixtures/contract';

// PF7: the impact page shows the changed files beside the blast-radius list,
// and a switch ends the range at the working tree.
const FILE = 'services/checkout-api/internal/api/json.go';

test.beforeEach(async ({ page }) => {
  test.skip(page.viewportSize()!.width !== 1440, 'behaviour does not depend on width');
  await answer(page, 'changes', {
    items: [
      { kind: 'changed', name: 'writeJSON', fqn: 'api.writeJSON', path: FILE, why: 'modified in this range; 3 direct, 0 further' },
      { kind: 'reached', name: 'Handler', fqn: 'api.Handler', path: 'a.go', confidence: 'exact', why: '1 hop(s) from a changed symbol' },
    ],
  }, '');
});

test('PF7: changed symbols sit beside the blast-radius list and a file opens its stored source', async ({ page }) => {
  await open(page, 'impact?base=HEAD~1&head=HEAD');
  const changed = page.getByRole('region', { name: 'Changed files' });
  await expect(changed).toContainText('writeJSON');
  await expect(changed).toContainText(FILE);
  await expect(page.locator('.diff-reach')).toContainText('Handler');
  await changed.locator('summary').first().click();
  await expect(changed.locator('.src .src-line').first()).toBeVisible();
});

test('PF7: the worktree switch ends the range at the working tree', async ({ page }) => {
  await open(page, 'impact?base=HEAD~1&head=HEAD');
  await page.getByLabel(/Include edits not yet committed/).check();
  await expect(page).toHaveURL(/head=WORKTREE/);
  await expect(page.getByLabel(/Include edits not yet committed/)).toBeChecked();
});
