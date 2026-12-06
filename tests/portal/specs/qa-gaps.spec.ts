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

  // Five types answer a route with a method called Serve. Each route page and
  // each row of the endpoint list must name the type's own, and the page must
  // say where the route is declared.
  test('a route is answered by the handler it names, and says where it is declared', async ({ page }) => {
    await open(page, `r/${encodeURIComponent('POST /v1/payments/{id}/capture')}`);
    await expect(page.locator('#view')).toContainText('Answered by CaptureHandler.Serve');
    await expect(page.locator('#view')).toContainText('routes.go:22');
    await expect(page.locator('#view')).not.toContainText('undefined');
    await open(page, `r/${encodeURIComponent('POST /v1/payments/{id}/refund')}`);
    await expect(page.locator('#view')).toContainText('Answered by RefundHandler.Serve');
  });

  test('the route list names each route\'s own handler and grades it', async ({ page }) => {
    await open(page, 'endpoints');
    // 270 routes, 50 to a page: find the two by the page's own filter.
    await page.getByRole('searchbox', { name: /Filter routes/ }).fill('/v1/payments/{id}/');
    const row = (sig: string) => page.locator('tr', { hasText: sig });
    await expect(row('/v1/payments/{id}/capture')).toContainText('CaptureHandler.Serve');
    await expect(row('/v1/payments/{id}/refund')).toContainText('RefundHandler.Serve');
    await expect(row('/v1/payments/{id}/capture')).not.toContainText('not graded');
  });

  test('a route reaches the tables its handler writes, as the map draws them', async ({ page }) => {
    await open(page, `r/${encodeURIComponent('POST /v1/payments/{id}/capture')}?tab=tables`);
    await expect(page.locator('#view')).toContainText('payments');
    await expect(page.locator('#view')).not.toContainText('reaches no table');
  });

  test('cards in a grid start on one line per row, and no tool-cost cell is cut', async ({ page }) => {
    await open(page, 'agents');
    await expect(page.locator('#view table tbody tr').first()).toBeVisible();
    const boxes = await page.locator('#view .cols').first().evaluate((c) => [...c.children].map((k) => {
      const r = k.getBoundingClientRect();
      return { left: Math.round(r.left), top: Math.round(r.top) };
    }));
    // A card to the right of another is on the same row, so it starts at the same height.
    for (let i = 1; i < boxes.length; i++) if (boxes[i].left > boxes[i - 1].left) expect(boxes[i].top).toBe(boxes[i - 1].top);
    const cut = await page.locator('#view table tbody tr td:nth-child(2)').evaluateAll((cells) => cells.filter((c) => c.scrollWidth > c.clientWidth + 1).length);
    expect(cut).toBe(0);
  });
});
