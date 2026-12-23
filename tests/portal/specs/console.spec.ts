import { test, expect, open, SYM } from '../fixtures/portal';
import type { Page } from '@playwright/test';

async function run(page: Page, cmd: string) {
  const input = page.locator('#terminal-input');
  await input.fill(cmd);
  await input.press('Enter');
}

test.describe('console', () => {
  test.skip(({ viewport }) => viewport!.width !== 1440, 'console behaviour does not depend on width');
  test.use({ permissions: ['clipboard-read', 'clipboard-write'] });

  test.beforeEach(async ({ page }) => {
    await open(page, 'home');
    await page.locator('#dock-btn').click();
    await expect(page.locator('#terminal-input')).toBeVisible();
  });

  test('W-13: Copy puts the output on the clipboard; Clear empties it', async ({ page }) => {
    await run(page, 'help');
    await expect(page.locator('#terminal-body')).toContainText('Available commands');
    // By id: a page can also carry "Copy" buttons beside its commands.
    await expect(page.locator('#dock-copy-btn')).toHaveAccessibleName('Copy');
    await page.locator('#dock-copy-btn').click();
    await expect.poll(() => page.evaluate(() => navigator.clipboard.readText())).toContain('Available commands');
    await page.locator('#dock-clear-btn').click();
    await expect(page.locator('#terminal-body .term-line')).toHaveCount(0);
  });

  test('W-13: a running command shows a live timer and Esc cancels it', async ({ page }) => {
    await page.route('**/api/v1/tools/context', () => { /* never answered: it runs until cancelled */ });
    await run(page, 'context change how a payment is captured');
    await expect(page.locator('#dock-status-text')).toHaveText(/Running: .* \d+\.\ds/);
    await page.keyboard.press('Escape');
    await expect(page.locator('#terminal-body .term-none').last()).toContainText('Cancelled');
  });

  test('W-13: file:line in an answer is a link to the file page', async ({ page }) => {
    await run(page, `callers ${SYM}`);
    const link = page.locator('#terminal-body a.term-link').first();
    await expect(link).toHaveText(/\/[\w.-]+\.go:\d+$/);
    await link.click();
    await expect(page).toHaveURL(/#\/f\/services\/checkout-api\/internal\/api\//);
  });

  test('W-13: SYSTEM METADATA is folded under its first line', async ({ page }) => {
    await run(page, 'overview');
    await expect(page.locator('#terminal-body details.term-meta')).toHaveCount(1);
    await expect(page.locator('#terminal-body details.term-meta')).not.toHaveAttribute('open', '');
    await expect(page.locator('#terminal-body')).not.toContainText('=== SYSTEM METADATA ===');
  });

  test('W-13: a name that is not indexed is "Not found", not a green tick', async ({ page }) => {
    await run(page, 'symbol ZzzNoSuchSymbolQq');
    await expect(page.locator('#terminal-body .term-none').last()).toContainText('Not found');
    await expect(page.locator('#terminal-body .term-good')).toHaveCount(0);
  });

  test('UI-POL-11: an unknown verb gets a hint, not a raw tool error', async ({ page }) => {
    await run(page, 'bogusverb foo');
    await expect(page.locator('#terminal-body .term-err').last()).toContainText("Unknown command 'bogusverb'. Type help");
  });
});
