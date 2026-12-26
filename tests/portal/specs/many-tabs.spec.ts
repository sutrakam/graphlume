import { test, expect, open } from '../fixtures/portal';

// A tab left open polls the revision route, which opens no runtime; only a
// moved revision (or a failed poll) asks overview again.
test('many tabs: eight pages polling freshness ask no tool question', async ({ browser, page }) => {
  await open(page, 'home');
  const pages = [page];
  for (let i = 1; i < 8; i++) {
    const p = await browser.newContext({ viewport: { width: 1280, height: 800 } }).then(async (c) => {
      await c.addCookies([{ name: 'graphlume_hub', value: process.env.PORTAL_HUB_COOKIE ?? '', url: process.env.PORTAL_URL!, httpOnly: true, sameSite: 'Strict' }]);
      await c.addInitScript((k) => localStorage.setItem('graphlume.page_key', k), process.env.PORTAL_PAGE_KEY ?? '');
      return c.newPage();
    });
    await open(p, 'home');
    pages.push(p);
  }
  const tools: string[] = [];
  const revisions: string[] = [];
  for (const p of pages) {
    p.on('request', (r) => {
      if (r.url().includes('/api/v1/tools/')) tools.push(r.url());
      if (r.url().endsWith('/api/v1/revision')) revisions.push(r.url());
    });
  }
  // Two polls each: the first records the revision, the second sees it unchanged.
  for (const p of pages) {
    await p.evaluate(async () => { await (window as any).pollFreshness?.(); await (window as any).pollFreshness?.(); });
  }
  expect(revisions.length).toBeGreaterThanOrEqual(16);
  expect(tools).toEqual([]);
});
