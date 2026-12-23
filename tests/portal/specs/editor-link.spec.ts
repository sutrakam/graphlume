import { test, expect, open } from '../fixtures/portal';

// PF2: open-in-editor links. The page may build a link for a fixed set of
// editor schemes and a repo-relative path only; anything else yields no link.
test('TestEditorLinkSchemesWhitelisted: only fixed schemes and repo-relative paths make a link', async ({ page }) => {
  test.skip(page.viewportSize()!.width !== 1440, 'behaviour does not depend on width');
  await open(page, 'home');
  const link = (scheme: string, root: string, path: string, line?: number) =>
    page.evaluate(([s, r, p, l]) => (window as any).editorLink(s, r, p, l), [scheme, root, path, line ?? 0] as const);

  expect(await link('vscode', '/work/my repo', 'src/a b.go', 12)).toBe('vscode://file//work/my%20repo/src/a%20b.go:12');
  expect(await link('cursor', '/work/repo', 'src/a.go')).toBe('cursor://file//work/repo/src/a.go');
  expect(await link('idea', '/work/repo', 'src/a.go', 3)).toBe('idea://open?file=%2Fwork%2Frepo%2Fsrc%2Fa.go&line=3');

  // Not in the set: no link, however the scheme is spelled.
  for (const bad of ['javascript', 'http', 'file', 'data', 'VSCODE', 'vscode:', '']) {
    expect(await link(bad, '/work/repo', 'src/a.go')).toBe('');
  }
  // Not repo-relative: no link.
  for (const bad of ['../etc/passwd', 'a/../../b', '/etc/passwd', 'C:\\x', 'a\\b', '', 'a\u0000b']) {
    expect(await link('vscode', '/work/repo', bad)).toBe('');
  }
  // A root that is not absolute: no link.
  expect(await link('vscode', 'work/repo', 'a.go')).toBe('');
  expect(await link('vscode', '', 'a.go')).toBe('');
});

test('PF2: the editor is chosen in the page and remembered', async ({ page }) => {
  test.skip(page.viewportSize()!.width !== 1440, 'behaviour does not depend on width');
  await open(page, 'home');
  expect(await page.evaluate(() => (window as any).editorScheme())).toBe('');
  await page.evaluate(() => (window as any).setEditorScheme('cursor'));
  await page.reload();
  expect(await page.evaluate(() => (window as any).editorScheme())).toBe('cursor');
  await page.evaluate(() => (window as any).setEditorScheme('javascript'));
  expect(await page.evaluate(() => (window as any).editorScheme())).toBe('');
});
