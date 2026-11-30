import { test, expect, open } from '../fixtures/portal';
import { answer, failsThenRetries } from '../fixtures/contract';

test('upkeep: the header says how far compiler proof has got, and leads to Index Health', async ({ page, viewport }) => {
  await open(page, 'home');
  const pill = page.locator('#proof-state');
  if (viewport!.width < 1440) {
    await expect(pill).toBeHidden();
    const w = await page.locator('#q').evaluate((el) => el.getBoundingClientRect().width);
    expect(w).toBeGreaterThanOrEqual(280);
    return;
  }
  await expect(pill).toHaveText(/^proof: (done|not run|failed|interrupted|\d+ of \d+)$/);
  await expect(pill).toHaveAttribute('href', '#/doctor');
});

test('upkeep: Index Health says what keeps the index current, and how to start', async ({ page }) => {
  await open(page, 'doctor');
  const sec = page.getByRole('region', { name: 'How this index is kept current' });
  await expect(sec).toContainText('Kept current by nothing yet.');
  await expect(sec).toContainText('git post-commit hook');
  await expect(sec.locator('.cmd code').filter({ hasText: /^graphlume hooks install$/ })).toBeVisible();
  await expect(sec).toContainText('Compiler proof:');
});

test('upkeep: the Agents page says whether Claude Code can call GraphLume here', async ({ page }) => {
  await open(page, 'agents');
  const sec = page.getByRole('region', { name: 'Claude Code on this machine' });
  await expect(sec).toContainText('Claude Code: not registered');
  await expect(sec.locator('.cmd code').filter({ hasText: /^graphlume install$/ })).toBeVisible();
});

test.describe('upkeep: states', () => {
  test.skip(({ viewport }) => viewport!.width !== 1440, 'states do not depend on width');

  test('hooks, a watcher and a registration read as such', async ({ page }) => {
    await answer(page, 'upkeep', {
      compiler_proof: { present: true, running: true, done: 1, total: 3, failed: 0, phase: 'running', summary: 'running, 1 of 3 indexers done' },
      keep_current: { mode: 'hooks+watch', hooks: { post_commit: true, post_merge: true, post_checkout: true }, watchers: 1 },
      claude_code: { mcp: { status: 'ok', detail: '~/.claude.json' }, status_line: { status: 'ok', detail: 'set in ~/.claude/settings.json' } },
      estate: { configured: false, members: 0 }, processes: [],
    });
    await open(page, 'doctor');
    await expect(page.locator('#proof-state')).toHaveText('proof: 1 of 3');
    await expect(page.getByRole('region', { name: 'How this index is kept current' })).toContainText('Kept current by git hooks and graphlume watch.');
    await open(page, 'agents');
    await expect(page.getByRole('region', { name: 'Claude Code on this machine' })).toContainText('Claude Code: registered');
  });

  test('a 500 offers Retry', async ({ page }) => {
    await failsThenRetries(page, 'doctor', 'upkeep', async () => {
      await expect(page.getByRole('region', { name: 'How this index is kept current' })).toContainText('Kept current by');
    });
  });
});
