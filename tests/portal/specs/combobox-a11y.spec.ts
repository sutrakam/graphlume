import { test, expect, open } from '../fixtures/portal';

// P24: the search box is a combobox. Its results are options with ids, grouped
// under labelled groups, and the box names the highlighted option through
// aria-activedescendant. No bare heading element may sit directly in the listbox.
test('P24: search options have ids, groups are labelled, activedescendant follows the arrows', async ({ page }) => {
  await open(page, 'home');
  const q = page.locator('#q');
  await q.focus();
  const jump = page.locator('#jump');
  await expect(jump).toHaveClass(/on/);

  const options = jump.locator('[role="option"]');
  const n = await options.count();
  expect(n).toBeGreaterThan(1);
  const ids = await options.evaluateAll((els) => els.map((e) => e.id));
  expect(ids.every((id) => id.length > 0)).toBe(true);
  expect(new Set(ids).size).toBe(ids.length);

  // Every direct child of the listbox is a group with an accessible name.
  const kids = await jump.evaluate((box) => [...box.children].map((c) => ({
    role: c.getAttribute('role'),
    labelled: !!c.getAttribute('aria-labelledby') && !!document.getElementById(c.getAttribute('aria-labelledby')!)?.textContent,
  })));
  expect(kids.length).toBeGreaterThan(0);
  for (const k of kids) { expect(k.role).toBe('group'); expect(k.labelled).toBe(true); }

  await expect(q).not.toHaveAttribute('aria-activedescendant', /.+/);
  await q.press('ArrowDown');
  await expect(q).toHaveAttribute('aria-activedescendant', ids[0]);
  await expect(options.first()).toHaveAttribute('aria-selected', 'true');
  await q.press('ArrowDown');
  await expect(q).toHaveAttribute('aria-activedescendant', ids[1]);
  await q.press('Escape');
  await expect(q).not.toHaveAttribute('aria-activedescendant', /.+/);
});
