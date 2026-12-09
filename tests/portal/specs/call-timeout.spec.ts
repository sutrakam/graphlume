import { test, expect, open, SYM } from '../fixtures/portal';

// P9: a tool call that never answers ends after 30 s with an error that names
// the tool and the timeout, instead of leaving the page waiting for ever.
test('P9: a stalled tool call fails after 30 s naming the tool and the timeout', async ({ page }) => {
  let asked = false;
  await page.route('**/api/v1/tools/callers', async () => { asked = true; /* never answered */ });
  await page.clock.install();
  await open(page, `s/${SYM}`);
  await expect.poll(() => asked).toBe(true);
  await page.clock.fastForward(31_000);
  await expect(page.locator('#view')).toContainText(/callers.*30 s/i);
});
