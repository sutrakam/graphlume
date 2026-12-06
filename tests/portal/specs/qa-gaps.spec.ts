import { test, expect, open } from '../fixtures/portal';

// Gaps a person finds by hand: lower-case names, a one-click Remove, and a
// mistyped console word that still went out as a request for a tool.
test.describe('hand-QA gaps', () => {
  test.skip(({ viewport }) => viewport!.width !== 1440, 'behaviour does not depend on width');

  test('a name typed in the wrong case offers the definition that differs only in case', async ({ page }) => {
    await open(page, 'search?q=capture');
    // Not offered as the answer: the page says the match is not exact.
    await expect(page.getByRole('heading', { level: 2, name: 'Defined as Capture' })).toBeVisible();
    await expect(page.locator('#view')).toContainText('Nothing is named capture exactly');
    await expect(page.locator('#view')).toContainText('differs only in capitalisation');
    // The exact spelling has no such note.
    await open(page, 'search?q=Capture');
    await expect(page.getByRole('heading', { level: 2, name: 'Defined as Capture' })).toBeVisible();
    await expect(page.locator('#view')).not.toContainText('differs only in capitalisation');
  });

  test('the palette lists the differently capitalised definition, labelled', async ({ page }) => {
    await open(page, 'home');
    await page.locator('#q').fill('capturehandler');
    await expect(page.locator('#jump')).toContainText('Defined as CaptureHandler (capitalised differently)');
  });

  test('text that is not an identifier is never put into a query', async ({ page }) => {
    const sql: string[] = [];
    page.on('request', (r) => { if (r.url().endsWith('/tools/graph')) sql.push(r.postData() ?? ''); });
    await open(page, `search?q=${encodeURIComponent("x') OR 1=1 --")}`);
    await expect(page.getByRole('heading', { level: 1 })).toContainText('Results for');
    expect(sql.filter((b) => b.includes('OR 1=1'))).toHaveLength(0);
  });

  test('Remove asks for a second click and does nothing on the first', async ({ page }) => {
    const changes: string[] = [];
    page.on('request', (r) => { if (r.method() === 'DELETE') changes.push(r.url()); });
    await open(page, 'indexes');
    const remove = page.getByRole('button', { name: /^Remove$/ }).first();
    await remove.click();
    await expect(page.getByRole('button', { name: /Click again to remove/ }).first()).toBeVisible();
    expect(changes).toHaveLength(0);
    // It disarms by itself.
    await expect(page.getByRole('button', { name: /^Remove$/ }).first()).toBeVisible({ timeout: 8000 });
    expect(changes).toHaveLength(0);
  });

  test('a mistyped console word is answered in the page and sends no tool request', async ({ page }) => {
    const asked: string[] = [];
    page.on('request', (r) => { if (/\/tools\/bogusverb/.test(r.url())) asked.push(r.url()); });
    await open(page, 'home');
    await page.locator('#dock-btn').click();
    await page.locator('#terminal-input').fill('bogusverb foo');
    await page.locator('#terminal-input').press('Enter');
    await expect(page.locator('#terminal-body .term-err').last()).toContainText("Unknown command 'bogusverb'. Type help");
    expect(asked).toHaveLength(0);
  });
});
