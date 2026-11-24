// Proves the helpers: role+name lookup, human click and typing, settled, diagnostics, focus, Back/Forward.

import { expect, test } from '../fixtures';
import { SELFTEST_DIR } from '../fixtures/env';
import { byRoleName, captureView, clickByRole, expectBackForward, expectFocusOnHeading, findControl, humanType, typeByRole, waitForSettled } from '../helpers';

test.use({ staticRoot: SELFTEST_DIR });

test('finds by role and name, clicks like a person, lands focus on the heading', async ({ page }) => {
  await page.goto('/');
  await waitForSettled(page);
  await expectFocusOnHeading(page, 'Overview');
  const before = await captureView(page);

  await clickByRole(page, 'link', 'Graph', { within: { role: 'navigation', name: 'Main navigation' } });
  await waitForSettled(page);
  await expectFocusOnHeading(page, 'Graph');
  const after = await captureView(page);
  expect(after.hash).toBe('#/graph');
  expect(after.active).toContain('Graph');

  await expectBackForward(page, before, after);
});

test('a control that cannot be found by role and name is an accessibility defect', async ({ page }) => {
  await page.goto('/');
  await expect(findControl(page, 'button', 'Nope, not here')).rejects.toThrow(/Accessibility defect: no button/);
  // Two links named "Open ..." with distinct names are fine; a duplicate name is a defect.
  await page.evaluate(() => {
    const a = document.createElement('a');
    a.href = '#/graph';
    a.textContent = 'Graph';
    document.querySelector('.page')!.append(a);
  });
  await expect(findControl(page, 'link', 'Graph')).rejects.toThrow(/2 controls match/);
});

test('waits for settled: a skeleton and a pending fetch are not settled', async ({ page }) => {
  await page.goto('/#/symbol');
  // The caller list loads after ~300 ms behind a skeleton.
  await expect(page.locator('[data-skeleton]')).toHaveCount(1);
  await waitForSettled(page);
  await expect(page.locator('[data-skeleton]')).toHaveCount(0);
  await expect(byRoleName(page, 'table', '')).toBeVisible();
});

test('waits for settled: right after a click it waits for the router, not just for a quiet DOM', async ({ page }) => {
  await page.goto('/');
  await waitForSettled(page);
  // Mimic Studio's router marker: body[data-nav] goes busy on hashchange and idle, with the rendered hash, 600 ms later.
  await page.evaluate(() => {
    const b = document.body;
    b.dataset.nav = 'idle';
    b.dataset.navHash = window.location.hash;
    window.addEventListener('hashchange', () => {
      b.dataset.nav = 'busy';
      setTimeout(() => {
        const done = document.createElement('p');
        done.id = 'repainted';
        done.textContent = 'repainted for ' + window.location.hash;
        document.querySelector('.page')!.append(done);
        b.dataset.nav = 'idle';
        b.dataset.navHash = window.location.hash;
      }, 600);
    });
  });
  await clickByRole(page, 'link', 'Graph', { within: { role: 'navigation', name: 'Main navigation' } });
  await waitForSettled(page, { quiet: 50 });
  expect(await page.locator('#repainted').count(), 'waitForSettled returned before the app repainted').toBe(1);
});

test('types with a per-key delay', async ({ page }) => {
  await page.goto('/');
  await clickByRole(page, 'button', 'Search or run a command');
  const dialog = page.getByRole('dialog', { name: 'Search and commands' });
  await expect(dialog).toBeVisible();
  const t0 = Date.now();
  await typeByRole(page, 'textbox', 'Search symbols', 'capture', { within: { role: 'dialog', name: 'Search and commands' } });
  expect(Date.now() - t0, 'typing 7 keys takes at least 7 x 30 ms').toBeGreaterThan(210);
  await expect(page.getByRole('textbox', { name: 'Search symbols' })).toHaveValue('capture');
  await humanType(page, page.getByRole('textbox', { name: 'Search symbols' }), '2', { clear: true });
  await expect(page.getByRole('textbox', { name: 'Search symbols' })).toHaveValue('2');
});

test('collects console errors, page errors, failed requests and HTTP errors', async ({ page, diag }) => {
  await page.goto('/');
  await waitForSettled(page);
  expect(diag.problems).toEqual([]);

  await page.evaluate(() => {
    console.error('boom');
    void fetch('/api/v1/tools/not-registered', { method: 'POST', body: '{}' });
    setTimeout(() => {
      throw new Error('uncaught');
    }, 0);
  });
  await expect.poll(() => diag.problems.map((p) => p.kind).sort()).toEqual(['console', 'http', 'pageerror']);
  await expect(diag.assertClean()).rejects.toThrow(/Page problems/);
  await diag.clear(); // the fixture would fail this test at teardown otherwise
});

test.describe('allowed responses', () => {
  test.use({ diagOptions: { allowResponses: [{ url: /tools\/not-registered/, status: 404 }] } });
  test('"Not available on this server" 404 does not fail the test', async ({ page }) => {
    await page.goto('/');
    await page.evaluate(() => fetch('/api/v1/tools/not-registered', { method: 'POST', body: '{}' }));
    await waitForSettled(page);
  });
});

test('the served page is CSP-clean', async ({ page, diag }) => {
  await page.goto('/');
  await waitForSettled(page);
  await diag.collectCsp();
  expect(diag.problems.filter((p) => p.kind === 'csp')).toEqual([]);
});
