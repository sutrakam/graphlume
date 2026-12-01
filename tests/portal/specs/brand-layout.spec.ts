import { test, expect, open } from '../fixtures/portal';
import type { Page } from '@playwright/test';

// What the owner saw on the live portal (2026-12-01): in dark mode the logo
// was #1967d2 and the primary button #8ab4f8; the header mixed 25, 28, 32 and
// 38px controls; "?" sat off-centre; Doctor and Refresh used an emoji and a
// text arrow; the logo stood 6px left of the nav icons; on the map the rail's
// labels wrapped to three lines or were clipped ("Dependenc") and the current
// section was a blob wider than its label. Each test below is one of those.

const SCHEMES = ['light', 'dark'] as const;

async function scheme(page: Page, s: 'light' | 'dark'): Promise<void> {
  await page.emulateMedia({ colorScheme: s });
}

const centreX = (page: Page, sel: string) => page.locator(sel).first().evaluate((el) => {
  const r = el.getBoundingClientRect();
  return r.left + r.width / 2;
});

// The Sutrakam kit (github.com/sutrakam/.github): a teal hub, #0e9f8e on
// light and #2dd4bf on dark; light text and buttons take the darker #0a7468.
const KIT = {
  light: { hub: 'rgb(14, 159, 142)', primary: 'rgb(10, 116, 104)' },
  dark: { hub: 'rgb(45, 212, 191)', primary: 'rgb(45, 212, 191)' },
};

for (const s of SCHEMES) {
  test(`brand: the logo hub and the primary button are the kit's teal (${s})`, async ({ page }) => {
    await open(page, 'home');
    await scheme(page, s);
    await expect.poll(() => page.locator('.logo-hub').evaluate((el) => getComputedStyle(el).fill)).toBe(KIT[s].hub);
    const primary = page.locator('#view .btn:not(.quiet)').first();
    await expect(primary).toBeVisible();
    await expect.poll(() => primary.evaluate((el) => getComputedStyle(el).backgroundColor)).toBe(KIT[s].primary);
  });
}

test('header: every control is 32px high and on one centre line', async ({ page }) => {
  await open(page, 'home');
  const boxes = await page.locator('.top').evaluate((top) => {
    const sel = '.project-chip, .hub-select, #q, .top-right > *';
    return [...top.querySelectorAll(sel)].filter((e) => e.getClientRects().length > 0).map((e) => {
      const r = e.getBoundingClientRect();
      return { id: e.id || e.className, h: Math.round(r.height * 2) / 2, mid: Math.round((r.top + r.height / 2) * 2) / 2 };
    });
  });
  expect(boxes.length).toBeGreaterThan(4);
  for (const b of boxes) expect(b.h, `${b.id} height`).toBe(32);
  const mids = new Set(boxes.map((b) => b.mid));
  expect([...mids], 'vertical centres').toHaveLength(1);
});

test('header: the shortcuts "?" is centred in its button', async ({ page }) => {
  await open(page, 'home');
  const off = await page.locator('#keys-btn').evaluate((btn) => {
    const b = btn.getBoundingClientRect();
    const range = document.createRange();
    range.selectNodeContents(btn);
    const g = range.getBoundingClientRect();
    return Math.abs((g.left + g.width / 2) - (b.left + b.width / 2));
  });
  expect(off).toBeLessThanOrEqual(1);
});

test('header: Refresh, Doctor, theme and Console draw an SVG icon, not an emoji or a text glyph', async ({ page }) => {
  await open(page, 'home');
  for (const sel of ['#reindex-btn', '#doctor-btn', '#theme', '#dock-btn']) {
    await expect(page.locator(`${sel} svg`), sel).toHaveCount(1);
    const text = (await page.locator(sel).textContent()) ?? '';
    expect(text, `${sel} text`).not.toMatch(/[←-⯿\u{1F300}-\u{1FAFF}]/u);
    const before = await page.locator(sel).evaluate((el) => getComputedStyle(el, '::before').content);
    expect(before, `${sel}::before`).toMatch(/^(none|normal)$/);
  }
});

for (const route of ['home', 'map']) {
  test(`header: the logo sits over the nav icons (${route})`, async ({ page }) => {
    await open(page, route);
    const logo = await centreX(page, '.logo');
    const icon = await centreX(page, '.side a .ic');
    expect(Math.abs(logo - icon), `logo centre ${logo}, nav icon centre ${icon}`).toBeLessThanOrEqual(1);
  });
}

test('header: the search placeholder is whole even beside a long index chip', async ({ page }) => {
  await open(page, 'home');
  await expect(page.locator('#index-state .chip-t')).toHaveCount(1);
  await page.locator('#index-state .chip-t').evaluate((el) => { el.textContent = 'rev 12 · 57a9560 · HEAD moved'; el.parentElement!.className = 'index-chip stale'; });
  const fits = await page.locator('#q').evaluate((el) => {
    const input = el as HTMLInputElement;
    const cs = getComputedStyle(input);
    const ctx = document.createElement('canvas').getContext('2d')!;
    ctx.font = cs.font;
    return ctx.measureText(input.placeholder).width <= input.clientWidth - parseFloat(cs.paddingLeft) - parseFloat(cs.paddingRight);
  });
  expect(fits).toBe(true);
});

test('nav: every section row is the same height', async ({ page }) => {
  await open(page, 'home');
  const heights = await page.locator('.side a').evaluateAll((els) => els.map((e) => Math.round(e.getBoundingClientRect().height)));
  expect(new Set(heights).size, `row heights ${heights.join(',')}`).toBe(1);
});

test.describe('the map rail', () => {
  test('each label is one line, whole, and every row is the same height', async ({ page }) => {
    await open(page, 'map');
    const rows = await page.locator('.side a').evaluateAll((els) => els.map((a) => {
      const label = [...a.querySelectorAll('span')].find((s) => getComputedStyle(s).display !== 'none' && s.getClientRects().length > 0
        && s.getBoundingClientRect().width > 1)!;
      const lh = parseFloat(getComputedStyle(label).lineHeight) || parseFloat(getComputedStyle(label).fontSize) * 1.3;
      return {
        name: a.dataset.section,
        lines: Math.round(label.getBoundingClientRect().height / lh),
        clipped: label.scrollWidth > label.clientWidth + 1 || label.getBoundingClientRect().right > a.getBoundingClientRect().right,
        h: Math.round(a.getBoundingClientRect().height),
      };
    }));
    for (const r of rows) {
      expect(r.lines, `${r.name} label lines`).toBe(1);
      expect(r.clipped, `${r.name} label clipped`).toBe(false);
    }
    expect(new Set(rows.map((r) => r.h)).size, `rail row heights ${rows.map((r) => r.h).join(',')}`).toBe(1);
  });

  test('each link keeps its full section name for a screen reader and a tooltip', async ({ page }) => {
    await open(page, 'map');
    await expect(page.getByRole('link', { name: 'Event Bus & Topics' })).toBeVisible();
    await expect(page.getByRole('link', { name: 'Dependencies' })).toBeVisible();
    await expect(page.locator('.side a[data-section="events"]')).toHaveAttribute('title', 'Event Bus & Topics');
  });

  test('the current section is a rounded tile inside the rail, not a pill wider than it', async ({ page }) => {
    await open(page, 'map');
    const cur = await page.locator('.side a[aria-current="page"]').evaluate((a) => {
      const r = a.getBoundingClientRect();
      const side = a.closest('.side')!.getBoundingClientRect();
      return { inside: r.left >= side.left && r.right <= side.right, radius: parseFloat(getComputedStyle(a).borderTopLeftRadius) };
    });
    expect(cur.inside).toBe(true);
    expect(cur.radius).toBeLessThanOrEqual(12);
  });
});
