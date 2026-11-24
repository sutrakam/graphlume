// Context pack builder: reads, every control of the inventory rows, states, keyboard, Back/Forward, spacing.
// Needs the synthetic fixture; run with STUDIO_PROJECT pointing at it (any copy of payments-platform works for these tests).

import { test, expect } from '../fixtures';
import { formatViolations } from '../audits/spacing-audit';
import { waitForSettled, byRoleName, currentHash } from '../helpers';
import type { Page } from '@playwright/test';

const TASK = 'Fix the capture retry that charges a payment twice';
// what the screen asks for: the chosen budget (16k by default), one page of 50
const ARGS = { task: TASK, max_tokens: 16000, limit: 50 };
const URL = '/#/pack?task=' + encodeURIComponent(TASK);

async function tool(page: Page, name: string, args: object) {
  const r = await page.request.post(`/api/v1/tools/${name}`, { data: args });
  return r.json();
}

async function total(page: Page): Promise<number> {
  const t = await page.locator('.pk-total').getAttribute('data-tokens');
  return Number(t);
}

async function copied(page: Page): Promise<string> {
  await byRoleName(page, 'button', 'Copy pack').click();
  return page.evaluate(() => navigator.clipboard.readText());
}

test.use({ permissions: ['clipboard-read', 'clipboard-write'] });

test.describe('Context pack builder', () => {
  test('lists exactly the items the context tool returned, in order, and says how many it cut', async ({ page }) => {
    await page.goto(URL);
    await waitForSettled(page);
    await expect(page.getByRole('heading', { level: 1, name: 'Context pack builder' })).toBeVisible();
    const answer = await tool(page, 'context', ARGS);
    const names: string[] = answer.result.items.map((i: { name: string }) => i.name);
    const shown = await page.locator('.pk-row .mono.b').allTextContents();
    expect(shown).toEqual(names);
    if (answer.result.page.next_offset) await expect(page.getByText(`Showing ${answer.result.items.length} of ${answer.result.page.total} items`)).toBeVisible();
    // every box is ticked: this task fits the 16k budget
    expect(await page.getByRole('checkbox', { name: /^Include / }).count()).toBe(names.length);
    await expect(page.locator('.pk-row .chk.on')).toHaveCount(names.length);
  });

  test('ticking a box updates the meter; the size equals the estimate of the text that is copied', async ({ page }) => {
    await page.goto(URL);
    await waitForSettled(page);
    const before = await total(page);
    const textBefore = await copied(page);
    expect(before).toBe(Math.ceil(textBefore.length / 4));
    const first = page.getByRole('checkbox', { name: /^Include / }).first();
    const name = (await first.getAttribute('aria-labelledby')) ? await page.locator('#' + (await first.getAttribute('aria-labelledby'))).textContent() : '';
    await first.click();
    await expect(first).toHaveAttribute('aria-checked', 'false');
    const after = await total(page);
    expect(after).toBeLessThan(before);
    const textAfter = await copied(page);
    expect(after).toBe(Math.ceil(textAfter.length / 4));
    expect(textAfter).not.toContain('### ' + String(name).replace('Include ', '') + '\n');
    // the item's own cost, shown on its row, is what the pack lost (within the heading rounding)
    const cost = Number((await page.locator('.pk-row').first().locator('.pk-tk').textContent())!.replace(/,/g, ''));
    expect(Math.abs(before - after - cost)).toBeLessThanOrEqual(2);
    await expect(page.getByText(/1 item left out/)).toBeVisible();
    // tick it back: exactly the first size again
    await first.click();
    expect(await total(page)).toBe(before);
    // the meter's accessible value is the same figure
    await expect(page.getByRole('meter', { name: /Pack size against the 16k budget/ })).toHaveAttribute('aria-valuenow', String(before));
  });

  test('untick everything: nothing to copy, a plain message instead of the preview', async ({ page }) => {
    await page.goto(URL);
    await waitForSettled(page);
    const boxes = page.getByRole('checkbox', { name: /^Include / });
    const n = await boxes.count();
    for (let i = 0; i < n; i++) await boxes.nth(i).click();
    await expect(byRoleName(page, 'button', 'Copy pack')).toBeDisabled();
    await expect(byRoleName(page, 'button', 'Download')).toBeDisabled();
    await expect(page.getByText('Tick at least one item to see the pack.')).toBeVisible();
  });

  test('token budget buttons set the budget, the URL, and Back/Forward restore it', async ({ page }) => {
    await page.goto(URL);
    await waitForSettled(page);
    const g = page.getByRole('group', { name: 'Token budget' });
    await expect(g.getByRole('button', { name: '16k' })).toHaveAttribute('aria-pressed', 'true');
    await g.getByRole('button', { name: '8k' }).click();
    await expect(g.getByRole('button', { name: '8k' })).toHaveAttribute('aria-pressed', 'true');
    expect(await currentHash(page)).toContain('budget=8k');
    await expect(page.getByText('of 8,000 tokens')).toBeVisible();
    await g.getByRole('button', { name: '32k' }).click();
    await expect(page.getByText('of 32,000 tokens')).toBeVisible();
    await page.goBack();
    await expect(page.getByText('of 8,000 tokens')).toBeVisible();
    await expect(g.getByRole('button', { name: '8k' })).toHaveAttribute('aria-pressed', 'true');
    await page.goBack();
    await expect(page.getByText('of 16,000 tokens')).toBeVisible();
    expect(await currentHash(page)).not.toContain('budget');
    await page.goForward();
    await page.goForward();
    await expect(page.getByText('of 32,000 tokens')).toBeVisible();
  });

  test('format buttons change the preview and the copied text (Markdown, XML, JSON)', async ({ page }) => {
    await page.goto(URL);
    await waitForSettled(page);
    const g = page.getByRole('group', { name: 'Format' });
    expect(await copied(page)).toMatch(/^# Task\n/);
    await g.getByRole('button', { name: 'XML' }).click();
    await expect(g.getByRole('button', { name: 'XML' })).toHaveAttribute('aria-pressed', 'true');
    const xml = await copied(page);
    expect(xml).toMatch(/^<context_pack>/);
    expect(xml).toContain('<task>' + TASK + '</task>');
    await expect(page.getByRole('region', { name: 'Pack text, XML' })).toBeVisible();
    await g.getByRole('button', { name: 'JSON' }).click();
    const json = JSON.parse(await copied(page));
    expect(json.task).toBe(TASK);
    const answer = await tool(page, 'context', ARGS);
    const inPack = json.sections.flatMap((s: { items: { name: string }[] }) => s.items.map((i) => i.name)).sort();
    expect(inPack).toEqual(answer.result.items.map((i: { name: string }) => i.name).sort());
    await page.goBack();
    await expect(g.getByRole('button', { name: 'XML' })).toHaveAttribute('aria-pressed', 'true');
  });

  test('Download saves the pack with the right name', async ({ page }) => {
    await page.goto(URL + '&format=json');
    await waitForSettled(page);
    const [dl] = await Promise.all([page.waitForEvent('download'), byRoleName(page, 'button', 'Download').click()]);
    expect(dl.suggestedFilename()).toBe('context-pack.json');
    const fs = await import('fs');
    const body = fs.readFileSync(await dl.path(), 'utf8');
    expect(JSON.parse(body).task).toBe(TASK);
  });

  test('Copy pack says so; Hide secrets is on and cannot be turned off; Send to agent is not offered', async ({ page }) => {
    await page.goto(URL);
    await waitForSettled(page);
    await byRoleName(page, 'button', 'Copy pack').click();
    await expect(page.getByText(/Pack copied \(/)).toBeVisible();
    const sw = page.getByRole('switch', { name: 'Hide secrets' });
    await expect(sw).toHaveAttribute('aria-checked', 'true');
    await expect(sw).toBeDisabled();
    await expect(page.getByText(/None found|\d+ hidden/)).toBeVisible();
    await expect(page.getByRole('button', { name: 'Send to agent' })).toHaveCount(0);
  });

  test('typing a task and pressing Enter builds a pack and puts the task in the URL', async ({ page }) => {
    await page.goto('/#/pack');
    await waitForSettled(page);
    await expect(page.getByRole('heading', { level: 2, name: 'Describe the task to build a pack' })).toBeVisible();
    const box = page.getByRole('textbox', { name: 'What do you want to do?' });
    await box.fill(TASK);
    await box.press('Enter');
    await expect(page.getByRole('heading', { level: 2, name: 'What’s included' })).toBeVisible();
    expect(decodeURIComponent(await currentHash(page))).toContain('task=' + TASK);
    await page.goBack();
    await expect(page.getByRole('heading', { level: 2, name: 'Describe the task to build a pack' })).toBeVisible();
    await page.goForward();
    await expect(page.getByRole('heading', { level: 2, name: 'What’s included' })).toBeVisible();
  });

  test('keyboard: a checkbox is reached by Tab and toggled with Space; the meter follows', async ({ page }) => {
    await page.goto(URL);
    await waitForSettled(page);
    const first = page.getByRole('checkbox', { name: /^Include / }).first();
    await first.focus();
    const before = await total(page);
    await page.keyboard.press('Space');
    await expect(first).toHaveAttribute('aria-checked', 'false');
    await expect(first).toBeFocused();
    expect(await total(page)).toBeLessThan(before);
    await page.keyboard.press('Space');
    expect(await total(page)).toBe(before);
  });

  test('the meter goes from Plenty of room to Close to the limit to Over budget as boxes are ticked', async ({ page }) => {
    // Test data for the states only: three items of 5,000 tokens each (20,000 characters of excerpt).
    const item = (n: string, i: number) => ({ confidence: 'exact', excerpt: 'x'.repeat(20000), fqn: `a/${n}.go:${n}`, kind: 'function', line: i, name: n, path: `a/${n}.go`, why: 'test data' });
    await page.route('**/api/v1/tools/context', (r) => r.fulfill({ json: { tool: 'context', text: '', is_error: false, result: { items: [item('One', 1), item('Two', 2), item('Three', 3)], summary: '3 item(s) for "t"' } } }));
    await page.goto(URL + '&budget=8k');
    await waitForSettled(page);
    const size = page.getByRole('region', { name: 'Size of the pack' });
    // one item (5,0xx tokens) fits in 8,000; the second would not, so it starts unticked
    await expect(size.locator('.chip')).toHaveText('Plenty of room');
    const boxes = page.getByRole('checkbox', { name: /^Include / });
    await expect(boxes.nth(0)).toHaveAttribute('aria-checked', 'true');
    await expect(boxes.nth(1)).toHaveAttribute('aria-checked', 'false');
    await expect(page.getByText(/2 items left out/)).toBeVisible();
    await boxes.nth(1).click();
    await expect(size.locator('.chip')).toHaveText('Over budget');
    await expect(page.getByRole('meter', { name: /Pack size against the 8k budget/ })).toHaveAttribute('aria-valuenow', '8000');
    expect(await total(page)).toBeGreaterThan(8000);
    // a new budget re-picks in the tool's order: at 16k all three fit (about 15,000 of 16,000), which is close to the limit
    await page.getByRole('group', { name: 'Token budget' }).getByRole('button', { name: '16k' }).click();
    await expect(boxes.nth(2)).toHaveAttribute('aria-checked', 'true');
    await expect(size.locator('.chip')).toHaveText('Close to the limit');
    await boxes.nth(2).click();
    await expect(size.locator('.chip')).toHaveText('Plenty of room');
    await boxes.nth(2).click();
    await expect(size.locator('.chip')).toHaveText('Close to the limit');
    await page.getByRole('group', { name: 'Token budget' }).getByRole('button', { name: '32k' }).click();
    await expect(size.locator('.chip')).toHaveText('Plenty of room');
  });

  test('the budget is sent to the tool and changes the pack it assembles (F03)', async ({ page }) => {
    const asked: number[] = [];
    page.on('request', (r) => { if (r.url().endsWith('/api/v1/tools/context')) asked.push(r.postDataJSON().max_tokens); });
    await page.goto(URL + '&budget=8k');
    await waitForSettled(page);
    const g = page.getByRole('group', { name: 'Token budget' });
    await g.getByRole('button', { name: '32k' }).click();
    await waitForSettled(page);
    expect(asked).toEqual([8000, 32000]);
    // the screen shows what the tool assembled for that budget
    const big = await tool(page, 'context', { ...ARGS, max_tokens: 32000 });
    expect(await page.locator('.pk-row .mono.b').allTextContents()).toEqual(big.result.items.map((i: { name: string }) => i.name));
    const small = await tool(page, 'context', { ...ARGS, max_tokens: 8000 });
    const excerpts = (a: any) => a.result.items.filter((i: { excerpt?: string }) => i.excerpt).reduce((n: number, i: { excerpt: string }) => n + i.excerpt.length, 0);
    expect(excerpts(big)).toBeGreaterThan(excerpts(small));
    // going back to 8k is answered from memory: no new request
    await page.goBack();
    await waitForSettled(page);
    expect(asked).toEqual([8000, 32000]);
  });

  test('the next page of items is offered and read; the new rows join the list (F04)', async ({ page }) => {
    await page.goto(URL);
    await waitForSettled(page);
    const first = await tool(page, 'context', ARGS);
    test.skip(!first.result.page.next_offset, 'this task fits one page');
    const total = first.result.page.total;
    const more = page.getByRole('button', { name: /^Show the next \d+$/ });
    await more.click();
    await waitForSettled(page);
    const second = await tool(page, 'context', { ...ARGS, offset: first.result.page.next_offset });
    const names = [...first.result.items, ...second.result.items].map((i: { name: string }) => i.name);
    expect(await page.locator('.pk-row .mono.b').allTextContents()).toEqual(names);
    await expect(page.getByRole('checkbox', { name: /^Include / }).nth(first.result.items.length)).toBeFocused();
    if (!second.result.page.next_offset) await expect(more).toHaveCount(0);
    else await expect(page.getByText(`Showing ${names.length} of ${total} items`)).toBeVisible();
  });

  test('each row shows the tool\'s relevance against the top item, in the tool\'s order (F05)', async ({ page }) => {
    await page.goto(URL);
    await waitForSettled(page);
    const items = (await tool(page, 'context', ARGS)).result.items;
    const top = items[0].relevance;
    expect(top).toBeGreaterThan(0);
    for (let i = 1; i < items.length; i++) expect(items[i].relevance).toBeLessThanOrEqual(items[i - 1].relevance);
    for (const k of [0, items.length - 1]) {
      const pct = Math.round((items[k].relevance / top) * 100);
      await expect(page.getByRole('meter', { name: `Relevance of ${items[k].name}: ${pct}% of the top item` }).first()).toBeVisible();
    }
  });

  test('environment, key and credential files never reach the list, the preview or the download (F01)', async ({ page }) => {
    // Test data: a server that (wrongly) offers a tracked environment template beside real code. Values are synthetic.
    const items = [
      { kind: 'configuration', name: 'LEDGER_DB_PASSWORD', path: 'deploy/.env.example', line: 2, confidence: 'high', relevance: 3, why: 'named by the task', excerpt: 'LEDGER_DB_PASSWORD=synthetic_pw_42' },
      { kind: 'configuration', name: 'TLS_KEY', path: 'deploy/tls.key', line: 1, confidence: 'high', relevance: 2.5, why: 'named by the task' },
      { kind: 'function', name: 'RotatePassword', path: 'ledger/rotate.go', line: 9, confidence: 'exact', relevance: 2, why: 'named by the task', excerpt: 'func RotatePassword() error { return nil }' },
    ];
    await page.route('**/api/v1/tools/context', (r) => r.fulfill({ json: { tool: 'context', text: '', is_error: false, result: { items, summary: '3 item(s)', page: { offset: 0, limit: 50, total: 3, returned: 3 } } } }));
    await page.goto(URL + '&format=json');
    await waitForSettled(page);
    expect(await page.locator('.pk-row .mono.b').allTextContents()).toEqual(['RotatePassword']);
    await expect(page.getByText('2 items from environment, key or credential files left out')).toBeVisible();
    const preview = page.getByRole('region', { name: 'Preview of the pack' });
    for (const bad of ['.env', 'tls.key', 'LEDGER_DB_PASSWORD', 'synthetic_pw_42']) await expect(preview).not.toContainText(bad);
    const [dl] = await Promise.all([page.waitForEvent('download'), byRoleName(page, 'button', 'Download').click()]);
    const fs = await import('fs');
    const body = fs.readFileSync(await dl.path(), 'utf8');
    for (const bad of ['.env', 'tls.key', 'LEDGER_DB_PASSWORD', 'synthetic_pw_42']) expect(body).not.toContain(bad);
  });

  test('Copy pack is announced once (F07)', async ({ page }) => {
    await page.goto(URL);
    await waitForSettled(page);
    await byRoleName(page, 'button', 'Copy pack').click();
    await expect(page.locator('.toast', { hasText: 'Pack copied' })).toHaveCount(1);
    await page.waitForTimeout(100);
    await expect(page.locator('.sr-only[role="status"], .sr-only[role="alert"]').filter({ hasText: 'Pack copied' })).toHaveCount(0);
  });

  test('an answer with no items is an empty state, not a blank card', async ({ page }) => {
    await page.route('**/api/v1/tools/context', (r) => r.fulfill({ json: { tool: 'context', text: 'No results.', result: { items: [], summary: 'No results.' }, is_error: false } }));
    await page.goto(URL);
    await waitForSettled(page);
    await expect(page.getByRole('heading', { level: 2, name: 'Nothing matched this task' })).toBeVisible();
  });

  test('a failing tool shows what failed, with Retry', async ({ page, diag }) => {
    let fail = true;
    await page.route('**/api/v1/tools/context', (r) => (fail ? r.fulfill({ status: 500, json: { error: 'boom' } }) : r.continue()));
    await page.goto(URL);
    await waitForSettled(page);
    await expect(page.getByRole('alert')).toContainText('The server could not answer');
    fail = false;
    diag.problems.length = 0;
    await page.getByRole('button', { name: 'Retry' }).click();
    await expect(page.getByRole('heading', { level: 2, name: 'What’s included' })).toBeVisible();
  });

  test.describe('tool not registered', () => {
    test.use({ diagOptions: { allowResponses: [{ url: /tools\/context/, status: 404 }] } });
    test('shows Not available with one line saying what turns it on', async ({ page }) => {
      await page.route('**/api/v1/tools/context', (r) => r.fulfill({ status: 404, json: { error: 'no such tool' } }));
      await page.goto(URL);
      await waitForSettled(page);
      await expect(page.getByRole('heading', { level: 2, name: 'Not available on this server' })).toBeVisible();
      await expect(page.getByText('Turns on when the server registers the context tool.')).toBeVisible();
    });
  });

  test('passes the spacing audit at 1440x960', async ({ page, auditSpacing }) => {
    test.skip(page.viewportSize()?.width !== 1440, 'the audit runs at 1440x960');
    await page.goto(URL);
    await waitForSettled(page);
    const v = await auditSpacing({ fitsViewport: true, ignore: ['.sr-only'] });
    expect(v, formatViolations(v)).toEqual([]);
  });
});
