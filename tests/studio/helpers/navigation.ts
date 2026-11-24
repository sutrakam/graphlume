// Focus-after-navigation and Back/Forward checks (plan 9.2 steps 4 and 6).

import { Page, expect } from '@playwright/test';
import { waitForSettled } from './settle';

export interface ViewSnapshot {
  hash: string;
  heading: string;
  /** Names of controls that are selected / pressed / current, sorted, for exact comparison. */
  active: string[];
}

export async function currentHash(page: Page): Promise<string> {
  return page.evaluate(() => window.location.hash);
}

export async function captureView(page: Page): Promise<ViewSnapshot> {
  return page.evaluate(() => {
    const h = document.querySelector('h1, [role="heading"][aria-level="1"]');
    const name = (e: Element): string => (e.getAttribute('aria-label') || (e as HTMLElement).innerText || '').replace(/\s+/g, ' ').trim();
    // An open overlay (a dialog) is not part of the view: it closes when the page changes and Back does not reopen it.
    const active = Array.from(document.querySelectorAll('[aria-selected="true"], [aria-pressed="true"], [aria-current]:not([aria-current="false"]), [aria-checked="true"]'))
      .filter((e) => !e.closest('[role="dialog"], dialog'))
      .map(name)
      .sort();
    return { hash: window.location.hash, heading: h ? name(h) : '', active };
  });
}

/**
 * Focus must land on the page heading after navigation (the heading carries tabindex="-1").
 * Pass the expected heading text, or omit to accept any heading.
 */
export async function expectFocusOnHeading(page: Page, name?: string | RegExp): Promise<void> {
  await expect
    .poll(
      async () =>
        page.evaluate(() => {
          const a = document.activeElement as HTMLElement | null;
          if (!a) return null;
          const isHeading = /^H[1-6]$/.test(a.tagName) || a.getAttribute('role') === 'heading';
          return isHeading ? (a.innerText || a.textContent || '').replace(/\s+/g, ' ').trim() : `NOT_HEADING:${a.tagName.toLowerCase()}`;
        }),
      { message: 'focus should land on the page heading after navigation', timeout: 5000 },
    )
    .not.toMatch(/^NOT_HEADING:|^null$/);
  if (name !== undefined) {
    const text = await page.evaluate(() => ((document.activeElement as HTMLElement).innerText || '').replace(/\s+/g, ' ').trim());
    if (typeof name === 'string') expect(text).toBe(name);
    else expect(text).toMatch(name);
  }
}

/**
 * Browser Back returns to the previous view exactly and Forward restores the new one.
 * Call after the action, with the views captured before and after it.
 */
export async function expectBackForward(page: Page, before: ViewSnapshot, after: ViewSnapshot): Promise<void> {
  await page.goBack();
  await waitForSettled(page);
  expect(await captureView(page), 'after Back the previous view is restored exactly').toEqual(before);
  await page.goForward();
  await waitForSettled(page);
  expect(await captureView(page), 'after Forward the new view is restored exactly').toEqual(after);
}
