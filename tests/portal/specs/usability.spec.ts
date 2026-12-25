import { test, expect, open, noHorizontalOverflow } from '../fixtures/portal';

const only = (page: { viewportSize(): { width: number } | null }, width: number) =>
  test.skip(page.viewportSize()!.width !== width, 'behaviour does not depend on width');

test('Skip to content moves the focus into the page and leaves the address alone', async ({ page }) => {
  only(page, 1440);
  await open(page, 'savings?days=30');
  const before = page.url();
  const skip = page.locator('a.skip');
  await skip.focus();
  await page.keyboard.press('Enter');
  await expect(page.locator('#view')).toBeFocused();
  expect(page.url()).toBe(before);
  await expect(page.locator('#view')).not.toContainText('No page at');
});

test('an address with a stray percent sign opens a page, not a blank one', async ({ page }) => {
  only(page, 1440);
  const errors: string[] = [];
  page.on('pageerror', (e) => errors.push(e.message));
  await open(page, 's/100%');
  await expect(page.locator('#view')).toContainText('100%');
  await open(page, 'nowhere/50%');
  await expect(page.locator('#view')).toContainText('No page at #/nowhere/50%');
  expect(errors).toEqual([]);
});

test('Home gives the number of things the index could not see, not how the answer was cut', async ({ page }) => {
  only(page, 1440);
  await page.route('**/api/v1/tools/blindspots', async (r) => {
    const res = await r.fetch();
    const body = await res.json();
    const lead = "10 result(s) were cut from this answer to fit its size and no page follows; narrow the request or raise its budget to see them.";
    body.result.summary = `INCOMPLETE — ${lead} 1234 things the index could not resolve in 5 kinds.`;
    body.result.reliability = { level: 'incomplete', lead };
    await r.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify(body) });
  });
  await open(page, 'home');
  await expect(page.getByText('1,234 things the index could not see')).toBeVisible();
  await expect(page.locator('#view')).not.toContainText('raise its budget');
  await expect(page.locator('#view')).not.toContainText('INCOMPLETE');
});

test('the Routes filter is in the address and survives Back', async ({ page }) => {
  only(page, 1440);
  await open(page, 'endpoints');
  await page.getByLabel('Filter routes by path or handler').fill('/bulk/r01');
  await page.getByLabel('Method').selectOption('GET');
  await expect(page).toHaveURL(/#\/endpoints\?.*q=%2Fbulk%2Fr01/);
  await expect(page).toHaveURL(/method=GET/);
  const row = page.locator('#view tbody tr').first();
  await expect(row).toContainText('/bulk/');
  await expect(page.locator('#view tbody tr')).toHaveCount(10);
  await row.locator('a.name').first().click();
  await expect(page).toHaveURL(/#\/r\//);
  await page.goBack();
  await expect(page.getByLabel('Filter routes by path or handler')).toHaveValue('/bulk/r01');
  await expect(page.getByLabel('Method')).toHaveValue('GET');
  await expect(page.locator('#view tbody tr')).toHaveCount(10);
});

test('the Savings period is in the address and survives a reload', async ({ page }) => {
  only(page, 1440);
  await open(page, 'savings');
  await page.getByLabel('Period').selectOption('30');
  await expect(page).toHaveURL(/#\/savings\?days=30/);
  await page.reload();
  await expect(page.getByLabel('Period')).toHaveValue('30');
});

test('a filter typed on Database tables, too, is in the address', async ({ page }) => {
  only(page, 1440);
  await open(page, 'tables');
  await page.getByLabel('Filter tables by name').fill('bulk_t01');
  await expect(page).toHaveURL(/#\/tables\?q=bulk_t01/);
  await page.reload();
  await expect(page.getByLabel('Filter tables by name')).toHaveValue('bulk_t01');
  await expect(page.locator('#view tbody tr')).toHaveCount(10);
});

test('Tool activity says whose calls it counts, and a page the reader left adds no failure', async ({ page }) => {
  only(page, 1440);
  await open(page, 'feed');
  const cards = page.locator('.metric-card');
  await expect(cards.first()).toBeVisible();
  await expect(page.locator('#view .lede')).not.toContainText('any caller');
  await expect(page.locator('#view .lede')).toContainText('this portal');
  await expect(page.locator('#view')).toContainText('Agents ask through servers of their own');
});

test('Raise accuracy prints no stray value under its button', async ({ page }) => {
  only(page, 1440);
  await open(page, 'doctor');
  await expect(page.locator('.proof-box')).toBeVisible();
  await expect(page.locator('.proof-box')).not.toContainText('false');
});

test('Agents & setup counts the default profile\u2019s tools from the server', async ({ page, request }) => {
  only(page, 1440);
  const body = await (await request.get(`${process.env.PORTAL_URL}api/v1/tools`)).json();
  expect(body.default_profile.tools.length).toBeGreaterThan(0);
  await open(page, 'agents');
  await expect(page.locator('#view')).toContainText(`The default profile (${body.default_profile.name}) exposes ${body.default_profile.tools.length}`);
});

test('a table on the bare page fades to the page\u2019s own colour at its edges', async ({ page }) => {
  only(page, 1280);
  await open(page, 'endpoints');
  const wrap = page.locator('#view .table-wrap').first();
  await expect(wrap).toBeVisible();
  const seen = await wrap.evaluate((el) => {
    const probe = document.createElement('i'); document.body.append(probe);
    const rgb = (v: string) => { probe.style.color = v; return getComputedStyle(probe).color; };
    const root = getComputedStyle(document.documentElement);
    const out = { image: getComputedStyle(el).backgroundImage, ground: rgb(root.getPropertyValue('--ground')), sheet: rgb(root.getPropertyValue('--sheet')) };
    probe.remove();
    return out;
  });
  expect(seen.image).toContain(seen.ground);
  expect(seen.image).not.toContain(seen.sheet);
});

test('Indexes shows whole project names beside its buttons', async ({ page }) => {
  await open(page, 'indexes');
  const names = page.locator('.indexes-table tbody tr td .name');
  // The page reads every project's state and size before it draws the table.
  await expect(names.first()).toBeVisible({ timeout: 30_000 });
  const cut = await names.evaluateAll((els) => els.filter((e) => e.scrollWidth > e.clientWidth + 1).map((e) => e.textContent));
  expect(cut).toEqual([]);
  await noHorizontalOverflow(page);
});

test('sidebar captions keep 4.5:1 against the row they are on', async ({ page }) => {
  only(page, 1440);
  for (const scheme of ['light', 'dark'] as const) {
    await page.emulateMedia({ colorScheme: scheme });
    await open(page, 'savings');
    const ratios = await page.locator('.side a').evaluateAll((links) => {
      const lum = (c: string) => {
        const [r, g, b] = (c.match(/[\d.]+/g) || []).map(Number).map((v) => { const s = v / 255; return s <= 0.03928 ? s / 12.92 : ((s + 0.055) / 1.055) ** 2.4; });
        return 0.2126 * r + 0.7152 * g + 0.0722 * b;
      };
      const ground = getComputedStyle(document.querySelector('.side')!).backgroundColor;
      return links.map((a) => {
        const bg = getComputedStyle(a).backgroundColor;
        const [x, y] = [lum(getComputedStyle(a.querySelector('.d')!).color), lum(bg === 'rgba(0, 0, 0, 0)' ? ground : bg)].sort((p, q) => q - p);
        return (x + 0.05) / (y + 0.05);
      });
    });
    expect(Math.min(...ratios), scheme).toBeGreaterThanOrEqual(4.5);
  }
});

test.describe('on a phone', () => {
  test.use({ viewport: { width: 375, height: 812 } });
  const routes = ['home', 'endpoints', 'tables', 'events', 'config', 'deps', 'doctor', 'health', 'blindspots', 'policy', 'invariants',
    'savings', 'feed', 'sql', 'agents', 'indexes', 'settings', 'estate', 'impact', 'change', 'path', 'explore', 's/writeJSON', 'search?q=payment', 'map'];
  for (const route of routes) {
    test(`${route} fits 375 px`, async ({ page }, info) => {
      test.skip(info.project.name !== 'desktop-1440', 'the phone width is set here');
      await open(page, route);
      await expect(page.locator('#view .busy')).toHaveCount(0, { timeout: 30_000 });
      await noHorizontalOverflow(page);
      // The console's bar is one line and its words do not run under its buttons.
      const dock = await page.evaluate(() => {
        const t = document.querySelector('.dock-status')!.getBoundingClientRect(); const c = document.querySelector('.dock-controls')!.getBoundingClientRect();
        return { textEnd: t.right, buttons: c.left, right: c.right };
      });
      expect(dock.textEnd).toBeLessThanOrEqual(dock.buttons);
      expect(dock.right).toBeLessThanOrEqual(375);
    });
  }
  test('the page comes before the list of sections, and search is reachable', async ({ page }, info) => {
    test.skip(info.project.name !== 'desktop-1440', 'the phone width is set here');
    await open(page, 'home');
    const y = await page.evaluate(() => document.querySelector('#view h1')!.getBoundingClientRect().top);
    expect(y).toBeLessThan(260);
    const q = await page.locator('#q').boundingBox();
    expect(q!.x).toBeGreaterThanOrEqual(0);
    expect(q!.x + q!.width).toBeLessThanOrEqual(375);
    expect(q!.width).toBeGreaterThan(250);
  });
});
