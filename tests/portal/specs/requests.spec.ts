import { test, expect, open, toolCalls } from '../fixtures/portal';

test.describe('one question per index revision', () => {
  test.skip(({ viewport }) => viewport!.width !== 1440, 'request counting does not depend on width');

  test('W-9: Home asks overview and coverage once, and a return visit asks neither again', async ({ page }) => {
    const calls = toolCalls(page);
    await open(page, 'home');
    await expect(page.getByText(/definitions and [\d,]+ relationships are indexed/)).toBeVisible();
    await expect(page.getByText(/% of the references the index could connect are connected/)).toBeVisible();
    expect(calls.get('overview')).toBe(1);
    expect(calls.get('coverage')).toBe(1);

    await page.locator('.side a[data-section="health"]').click();
    await expect(page.getByRole('heading', { name: 'How complete the index is' })).toBeVisible();
    await expect(page.locator('#view .busy')).toHaveCount(0);
    await page.locator('a.brand').click();
    await expect(page.getByText(/definitions and [\d,]+ relationships are indexed/)).toBeVisible();
    expect(calls.get('overview')).toBe(1);
    expect(calls.get('coverage')).toBe(1);
  });
});
