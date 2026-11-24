// `npm run baselines`: renders every board of the mock at 1440x960 into tests/studio/baseline/<Board>.png,
// plus the Rail, RailSlim and TopBar components as element crops.
//
// The mock needs its canvas runtime (support.js) beside the .dc.html files, so it renders from the
// prepared folder STUDIO_MOCK_DIR (default <acceptance>/mock-render), served by a tiny static server.
// Fonts come from the mock's own Google Fonts links; they are cached under .out/fontcache so repeat
// runs are identical and work offline.

import { expect, test } from '@playwright/test';
import * as crypto from 'crypto';
import * as fs from 'fs';
import * as path from 'path';
import { BASELINE_DIR, CACHE_DIR, MOCK_RENDER_DIR, STUDIO_ROOT, ensureDir } from '../fixtures/env';
import { StaticServer, startStaticServer } from '../fixtures/static-server';

export const BOARDS = [
  'Home', 'Palette', 'Navigation', 'Graph', 'Structure', 'Symbol', 'Inventory', 'Tour', 'Health', 'Pack', 'Refactor',
  'Review', 'Policy', 'Estate', 'Supply', 'Ownership', 'Agents', 'Admin', 'Onboarding', 'Settings', 'Access', 'Backend',
];
const COMPONENTS: Array<{ name: string; selector: string }> = [
  { name: 'Rail', selector: '.rail' },
  { name: 'RailSlim', selector: '.rail.slim' },
  { name: 'TopBar', selector: 'header.top' },
];

test.describe.configure({ mode: 'serial' });

let server: StaticServer;
const fontCache = ensureDir(path.join(CACHE_DIR, 'fontcache'));

test.beforeAll(async () => {
  if (!fs.existsSync(path.join(MOCK_RENDER_DIR, 'support.js'))) {
    throw new Error(`Mock render folder not found or incomplete: ${MOCK_RENDER_DIR} (needs the .dc.html files, studio.css and support.js). Set STUDIO_MOCK_DIR.`);
  }
  ensureDir(BASELINE_DIR);
  server = await startStaticServer(MOCK_RENDER_DIR);
});
test.afterAll(async () => {
  await server?.close();
});

async function render(page: import('@playwright/test').Page, board: string): Promise<void> {
  await page.route(/^https:\/\/fonts\.(googleapis|gstatic)\.com\//, async (route) => {
    const url = route.request().url();
    const key = path.join(fontCache, crypto.createHash('sha1').update(url).digest('hex'));
    if (fs.existsSync(key + '.body')) {
      const meta = JSON.parse(fs.readFileSync(key + '.json', 'utf8')) as { contentType: string };
      await route.fulfill({ status: 200, body: fs.readFileSync(key + '.body'), contentType: meta.contentType, headers: { 'access-control-allow-origin': '*' } });
      return;
    }
    const res = await route.fetch();
    const body = await res.body();
    if (res.ok()) {
      fs.writeFileSync(key + '.body', body);
      fs.writeFileSync(key + '.json', JSON.stringify({ contentType: res.headers()['content-type'] || 'application/octet-stream' }));
    }
    await route.fulfill({ response: res, body });
  });
  await page.goto(`${server.baseURL}/${board}.dc.html`);
  // The canvas runtime replaces <dc-import>, <sc-for>, <sc-if> and {{ }} placeholders. Wait until none is left.
  await page.waitForFunction(
    () => !document.querySelector('dc-import, sc-for, sc-if') && !/\{\{/.test(document.body.innerText) && !!document.querySelector('.app, .rail, .top'),
    undefined,
    { timeout: 20_000 },
  );
  // Force the faces to load even on components with no text, then wait for them.
  await page.evaluate(() =>
    Promise.all(['400 13px Inter', '500 13px Inter', '600 13px Inter', '650 13px Inter', '400 12px "JetBrains Mono"'].map((f) => document.fonts.load(f))).then(() => document.fonts.ready),
  );
  await page.waitForFunction(() => document.fonts.status === 'loaded' && document.fonts.check('13px Inter'), undefined, { timeout: 15_000 });
  await page.addStyleTag({ content: '*,*::before,*::after{animation:none!important;transition:none!important;caret-color:transparent!important}' });
  await page.waitForTimeout(150);
}

for (const board of BOARDS) {
  test(`baseline ${board}`, async ({ page }) => {
    await render(page, board);
    await page.screenshot({ path: path.join(BASELINE_DIR, `${board}.png`), clip: { x: 0, y: 0, width: 1440, height: 960 }, animations: 'disabled' });
  });
}

for (const c of COMPONENTS) {
  test(`baseline component ${c.name}`, async ({ page }) => {
    await render(page, c.name);
    const el = page.locator(c.selector).first();
    await expect(el).toBeVisible();
    await el.screenshot({ path: path.join(BASELINE_DIR, `${c.name}.png`), animations: 'disabled' });
  });
}

void STUDIO_ROOT;
