// Refactor dry run: Rename, Move, Apply a patch. Reads are compared with the tool answers; every control of the inventory rows is used.

import { test, expect } from '../fixtures';
import { formatViolations } from '../audits/spacing-audit';
import { waitForSettled, byRoleName, currentHash, captureView, expectBackForward } from '../helpers';
import type { Page } from '@playwright/test';

const SYMBOL = 'PaymentService.Capture';
const NEW = 'CapturePayment';
const RENAME = `/#/refactor/rename?name=${encodeURIComponent(SYMBOL)}&to=${NEW}`;
const DEF_FILE = 'services/checkout-api/internal/payments/service.go';

// A real diff of the fixture: renames the method (the callers then stop compiling).
const DIFF = [
  `diff --git a/${DEF_FILE} b/${DEF_FILE}`,
  'index 48bde48..88b1a1b 100644',
  `--- a/${DEF_FILE}`,
  `+++ b/${DEF_FILE}`,
  '@@ -46,7 +46,7 @@ func (s *PaymentService) Get(ctx context.Context, id string) (core.Payment, erro',
  ' ',
  ' // Capture captures an authorised payment and posts it to the ledger. Calling it',
  ' // again with the same idempotency key returns the first result.',
  '-func (s *PaymentService) Capture(ctx context.Context, id, key string) (core.Payment, error) {',
  '+func (s *PaymentService) CapturePayment(ctx context.Context, id, key string) (core.Payment, error) {',
  ' \tif first, seen, err := s.idem.Check(ctx, key); err != nil {',
  '',
].join('\n');

test.use({ permissions: ['clipboard-read', 'clipboard-write'] });

async function tool(page: Page, name: string, args: object) {
  const r = await page.request.post(`/api/v1/tools/${name}`, { data: args });
  return r.json();
}

const filesNav = (page: Page) => page.getByRole('navigation', { name: /^Files/ });

test.describe('Refactor: rename', () => {
  test('tiles, files and risks equal the answers of rename, plan and tests', async ({ page }) => {
    await page.goto(RENAME);
    await waitForSettled(page);
    await expect(page.getByRole('heading', { level: 1, name: 'Refactor dry run' })).toBeVisible();
    const ra = await tool(page, 'rename', { name: SYMBOL, new_name: NEW, limit: 200 });
    const plan = ra.result.rename_plan;
    const sites = [...plan.apply, ...plan.review];
    const exact = sites.filter((s: { confidence: string }) => s.confidence === 'exact').length;
    await expect(page.getByText('Proved exact by the compiler').locator('..').locator('.rf-fig')).toHaveText(String(exact));
    // "Skipped" is the "bound to other definitions" figure of the tool's own note
    const note = ra.result.notes.find((n: string) => /bound to other definitions/.test(n));
    const skipped = Number(/(\d+) bound to other definitions/.exec(note)![1]);
    await expect(page.getByText('Left alone: they use another definition').locator('..').locator('.rf-fig')).toHaveText(String(skipped));
    // files: the definition's file first, then one row per file with sites
    const files = [...new Set(sites.map((s: { path: string }) => s.path))];
    const expected = [DEF_FILE, ...files.filter((f) => f !== DEF_FILE)];
    const rows = filesNav(page).locator('a.row-i');
    await expect(rows).toHaveCount(expected.length);
    const hrefs = await rows.evaluateAll((els) => els.map((e) => decodeURIComponent(e.getAttribute('href') || '')));
    expect(hrefs.map((h) => /file=(.*)$/.exec(h)![1])).toEqual(expected);
    for (const f of files) {
      const n = sites.filter((s: { path: string }) => s.path === f).length;
      await expect(filesNav(page).locator('a.row-i', { hasText: f.split('/').pop()! }).first()).toContainText(`${n} ${n === 1 ? 'edit' : 'edits'}`);
    }
    // the sentence over the form
    await expect(page.getByText(`${sites.length} sites · ${expected.length} files, including the definition`)).toBeVisible();
    // risks come from the tools' own notes
    const risks = page.getByRole('region', { name: 'Look at these first' });
    await expect(risks).toContainText('The plan is not complete');
    await expect(risks.locator('.chip')).toHaveText(String(await risks.locator('.rf-look').count()));
    const tests = await tool(page, 'tests', { symbol: SYMBOL });
    const n = tests.result.items.filter((i: { kind: string }) => i.kind === 'test').length;
    await expect(page.getByRole('heading', { level: 2, name: `Then run these ${n} tests` })).toBeVisible();
  });

  test('choosing a file shows its real lines before and after; the URL carries the choice; Back and Forward restore it', async ({ page }) => {
    await page.goto(RENAME);
    await waitForSettled(page);
    const before = await captureView(page);
    // the definition's file is shown first
    const diff0 = page.getByRole('region', { name: `Changes in ${DEF_FILE}` });
    await expect(diff0.locator('.cl.del')).toContainText('func (s *PaymentService) Capture(');
    await expect(diff0.locator('.cl.add')).toContainText('func (s *PaymentService) CapturePayment(');
    const ra = await tool(page, 'rename', { name: SYMBOL, new_name: NEW, limit: 200 });
    const testSites = ra.result.rename_plan.apply.filter((s: { path: string }) => s.path.endsWith('service_test.go'));
    await filesNav(page).getByRole('link', { name: /service_test\.go/ }).click();
    await expect(filesNav(page).getByRole('link', { name: /service_test\.go/ })).toHaveAttribute('aria-current', 'true');
    await waitForSettled(page);
    const after = await captureView(page);
    expect(decodeURIComponent(await currentHash(page))).toContain('file=services/checkout-api/internal/payments/service_test.go');
    const diff = page.getByRole('region', { name: /Changes in .*service_test\.go/ });
    await expect(diff.locator('.cl.del')).toHaveCount(testSites.length);
    await expect(diff.locator('.cl.add')).toHaveCount(testSites.length);
    for (const s of testSites) await expect(diff.locator('.cl.add', { has: page.locator('.ln', { hasText: new RegExp(`^${s.line}$`) }) })).toContainText('CapturePayment');
    await expect(filesNav(page).getByRole('link', { name: /service_test\.go/ })).toHaveAttribute('aria-current', 'true');
    await expect(filesNav(page).getByRole('link', { name: /service_test\.go/ })).toBeFocused();
    await expectBackForward(page, before, after);
  });

  test('Apply is shown disabled with the reason; Save as patch is not offered; Copy command and Copy for agent copy real text', async ({ page }) => {
    await page.goto(RENAME);
    await waitForSettled(page);
    const apply = byRoleName(page, 'button', /^Apply \d+ safe edits?$/);
    await expect(apply).toBeDisabled();
    await expect(page.getByText('Writes are off.')).toBeVisible();
    await expect(page.getByRole('button', { name: 'Save as patch' })).toHaveCount(0);
    await byRoleName(page, 'button', 'Copy command').click();
    const cmd = await page.evaluate(() => navigator.clipboard.readText());
    expect(cmd).toMatch(/^\(cd services\/checkout-api\/internal\/\S+ && go test -run '\^\(.+\)\$' \.\)/);
    const tests = await tool(page, 'tests', { symbol: SYMBOL });
    for (const t of tests.result.items.filter((i: { kind: string }) => i.kind === 'test')) expect(cmd).toContain(t.name);
    await expect(page.locator('.toast-msg', { hasText: 'Command copied' })).toBeVisible();
    await byRoleName(page, 'button', 'Copy for agent').click();
    const brief = await page.evaluate(() => navigator.clipboard.readText());
    expect(brief).toContain(`# Rename ${SYMBOL} to ${NEW}`);
    expect(brief).toContain(`Definition: ${DEF_FILE}:49`);
    expect(brief).toContain('services/checkout-api/internal/api/capture.go:19');
  });

  test('the tests box lists the tests of the tests tool when opened; keyboard reaches the file links', async ({ page }) => {
    await page.goto(RENAME);
    await waitForSettled(page);
    const tests = (await tool(page, 'tests', { symbol: SYMBOL })).result.items.filter((i: { kind: string }) => i.kind === 'test');
    const toggle = page.getByRole('button', { name: `Show the ${tests.length} tests` });
    await expect(toggle).toHaveAttribute('aria-expanded', 'false');
    await toggle.click();
    await expect(page.getByRole('button', { name: `Hide the ${tests.length} tests` })).toHaveAttribute('aria-expanded', 'true');
    expect(await page.locator('.rf-tests li .mono').allTextContents()).toEqual(tests.map((t: { name: string }) => t.name));
    // keyboard: focus a file link and press Enter
    const link = filesNav(page).getByRole('link', { name: /capture\.go/ });
    await link.focus();
    await page.keyboard.press('Enter');
    await expect(link).toHaveAttribute('aria-current', 'true');
    expect(decodeURIComponent(await currentHash(page))).toContain('file=services/checkout-api/internal/api/capture.go');
    await expect(link).toBeFocused();
  });

  test('the form: Enter in the new-name field previews; a bad name is refused before any tool call', async ({ page }) => {
    await page.goto('/#/refactor/rename');
    await waitForSettled(page);
    await expect(page.getByRole('heading', { level: 2, name: 'Choose a symbol and a new name' })).toBeVisible();
    let calls = 0;
    await page.route('**/api/v1/tools/rename', (r) => { calls++; return r.continue(); });
    await page.getByRole('textbox', { name: 'Symbol to rename' }).fill(SYMBOL);
    const to = page.getByRole('textbox', { name: 'New name' });
    await to.fill('Bad Name');
    await to.press('Enter');
    await expect(page.getByRole('alert').filter({ hasText: 'not a valid name' })).toBeVisible();
    expect(calls).toBe(0);
    await to.fill(NEW);
    await to.press('Enter');
    await expect(page.getByRole('navigation', { name: /^Files/ })).toBeVisible();
    expect(calls).toBe(1);
    expect(decodeURIComponent(await currentHash(page))).toContain(`name=${SYMBOL}&to=${NEW}`);
  });

  test('an unknown symbol is an empty state with the tool\'s own words', async ({ page }) => {
    await page.goto('/#/refactor/rename?name=NoSuchThing&to=Other');
    await waitForSettled(page);
    await expect(page.getByRole('heading', { level: 2, name: 'No symbol named “NoSuchThing”' })).toBeVisible();
  });

  test('an ambiguous name lists its definitions; choosing one adds path and line to the URL and shows its plan', async ({ page }) => {
    await page.goto('/#/refactor/rename?name=Run&to=Go');
    await waitForSettled(page);
    const ra = await tool(page, 'rename', { name: 'Run', new_name: 'Go' });
    const cands = ra.result.items.filter((i: { kind: string }) => i.kind === 'candidate');
    await expect(page.getByRole('heading', { level: 2, name: 'Which “Run” do you mean?' })).toBeVisible();
    const links = page.getByRole('region', { name: 'Which definition?' }).getByRole('link');
    await expect(links).toHaveCount(cands.length);
    await links.first().click();
    await waitForSettled(page);
    // F11: focus moves to the screen heading, not to the page body
    await expect(page.getByRole('heading', { level: 1, name: 'Refactor dry run' })).toBeFocused();
    expect(decodeURIComponent(await currentHash(page))).toContain('path=' + cands[0].path);
    expect(await currentHash(page)).toContain('line=' + cands[0].line);
    await expect(page.getByRole('navigation', { name: /^Files/ })).toBeVisible();
    await page.goBack();
    await expect(page.getByRole('heading', { level: 2, name: 'Which “Run” do you mean?' })).toBeVisible();
  });

  test('every file of the plan shows each of its edits as a removed and an added line (F08)', async ({ page }) => {
    await page.goto(RENAME);
    await waitForSettled(page);
    const ra = await tool(page, 'rename', { name: SYMBOL, new_name: NEW, limit: 200 });
    const sites = [...ra.result.rename_plan.apply, ...ra.result.rename_plan.review];
    // every site carries its own source line, so the diff never depends on an excerpt that stops short of it
    for (const s of sites) expect(s.text, `${s.path}:${s.line}`).toContain(SYMBOL.split('.').pop());
    const files = [...new Set(sites.map((x: { path: string }) => x.path))] as string[];
    for (const f of files) {
      await filesNav(page).locator('a.row-i', { has: page.locator(`[title="${f}"]`) }).click();
      await waitForSettled(page);
      const n = sites.filter((x: { path: string }) => x.path === f).length + (f === DEF_FILE ? 1 : 0);
      const diff = page.getByRole('region', { name: 'Changes in ' + f });
      await expect(diff.locator('.cl.del')).toHaveCount(n);
      await expect(diff.locator('.cl.add')).toHaveCount(n);
      await expect(page.getByRole('region', { name: 'Edits in the selected file' })).toContainText(`${n} of ${n} ${n === 1 ? 'change' : 'changes'} shown`);
      await expect(page.getByText('the server did not return text')).toHaveCount(0);
    }
  });

  test('a reserved word is refused as a new name, in the language of the symbol (F09)', async ({ page }) => {
    await page.goto(`/#/refactor/rename?name=${encodeURIComponent(SYMBOL)}&to=range`);
    await waitForSettled(page);
    await expect(page.getByRole('alert').filter({ hasText: '"range" is a reserved word in Go' })).toBeVisible();
    await expect(page.getByRole('heading', { level: 2, name: 'Check the new name' })).toBeVisible();
    await expect(page.getByText('Proved exact by the compiler')).toHaveCount(0);
    await expect(page.getByRole('button', { name: /^Apply \d+ safe/ })).toHaveCount(0);
  });

  test('the suggested test command runs as given from the project root (F10)', async ({ page, studio }) => {
    await page.goto(RENAME);
    await waitForSettled(page);
    await byRoleName(page, 'button', 'Copy command').click();
    const cmd = await page.evaluate(() => navigator.clipboard.readText());
    const { execSync } = await import('child_process');
    // offline: the fixture's modules build from what is vendored or cached; the point is that the paths resolve from the root
    const out = execSync(cmd, { cwd: studio.project, shell: '/bin/sh', env: { ...process.env, GOFLAGS: '-mod=mod', GOPROXY: 'off', GOWORK: 'off' }, encoding: 'utf8', timeout: 240000 });
    expect(out).toMatch(/^ok\s/m);
    expect(out).not.toMatch(/^FAIL/m);
  });

  test('references that belong to another definition of the name are listed, not only counted (F12)', async ({ page }) => {
    // Capture is defined more than once in the fixture (the service method and the gateways)
    await page.goto('/#/refactor/rename?name=Capture&to=Take');
    await waitForSettled(page);
    const ra = await tool(page, 'rename', { name: 'Capture', new_name: 'Take' });
    test.skip(ra.result.outcome !== 'ambiguous_name', 'needs a name with several definitions');
    const cand = ra.result.items.filter((i: { kind: string }) => i.kind === 'candidate')[0];
    await page.getByRole('region', { name: 'Which definition?' }).getByRole('link').first().click();
    await waitForSettled(page);
    const plan = (await tool(page, 'rename', { name: 'Capture', new_name: 'Take', path: cand.path, line: cand.line, limit: 200 })).result.rename_plan;
    const risks = page.getByRole('region', { name: 'Look at these first' });
    const left = risks.locator('.rf-look', { hasText: 'Left alone: uses another definition' });
    await expect(left).toHaveCount((plan.skipped || []).length);
    for (const sk of plan.skipped || []) await expect(risks).toContainText(`${sk.path}:${sk.line}`);
  });

  test('file rows show the file name with nothing clipped in front of it; the risks card keeps its rows at this width (F13)', async ({ page }) => {
    await page.goto(RENAME);
    await waitForSettled(page);
    const ra = await tool(page, 'rename', { name: SYMBOL, new_name: NEW, limit: 200 });
    const files = [DEF_FILE, ...new Set([...ra.result.rename_plan.apply, ...ra.result.rename_plan.review].map((x: { path: string }) => x.path))];
    const titles = await filesNav(page).locator('a.row-i .row-title').allTextContents();
    expect(titles).toEqual([...new Set(files)].map((f) => f.split('/').pop()));
    const first = page.getByRole('region', { name: 'Look at these first' });
    expect((await first.boundingBox())!.height).toBeGreaterThanOrEqual(160);
  });

  test('the three kinds are buttons that change the route; Back returns', async ({ page }) => {
    await page.goto(RENAME);
    await waitForSettled(page);
    const g = page.getByRole('group', { name: 'Kind of change' });
    await expect(g.getByRole('button', { name: 'Rename' })).toHaveAttribute('aria-pressed', 'true');
    await g.getByRole('button', { name: 'Move' }).click();
    await waitForSettled(page);
    expect(await currentHash(page)).toBe('#/refactor/move');
    await expect(g.getByRole('button', { name: 'Move' })).toHaveAttribute('aria-pressed', 'true');
    await g.getByRole('button', { name: 'Apply a patch' }).click();
    await waitForSettled(page);
    expect(await currentHash(page)).toBe('#/refactor/patch');
    await page.goBack();
    await expect(page.getByRole('heading', { level: 2, name: /Choose a symbol and where it goes/ })).toBeVisible();
    await page.goBack();
    await expect(page.getByRole('navigation', { name: /^Files/ })).toBeVisible();
    await page.goForward();
    await expect(page.getByRole('heading', { level: 2, name: /Choose a symbol and where it goes/ })).toBeVisible();
  });

  test.describe('rename tool not registered', () => {
    test.use({ diagOptions: { allowResponses: [{ url: /tools\/rename/, status: 404 }] } });
    test('shows Not available, not an error', async ({ page }) => {
      await page.route('**/api/v1/tools/rename', (r) => r.fulfill({ status: 404, json: { error: 'no' } }));
      await page.goto(RENAME);
      await waitForSettled(page);
      await expect(page.getByRole('heading', { level: 2, name: 'Not available on this server' })).toBeVisible();
    });
  });

  test('a failing rename shows what failed, with Retry', async ({ page, diag }) => {
    let fail = true;
    await page.route('**/api/v1/tools/rename', (r) => (fail ? r.fulfill({ status: 500, json: { error: 'boom' } }) : r.continue()));
    await page.goto(RENAME);
    await waitForSettled(page);
    await expect(page.locator('.err')).toContainText('The server could not answer');
    fail = false;
    diag.problems.length = 0;
    await page.getByRole('button', { name: 'Retry' }).click();
    await expect(page.getByRole('navigation', { name: /^Files/ })).toBeVisible();
  });

  test('passes the spacing audit at 1440x960', async ({ page, auditSpacing }) => {
    test.skip(page.viewportSize()?.width !== 1440, 'the audit runs at 1440x960');
    await page.goto(RENAME);
    await waitForSettled(page);
    await expect(page.locator('.rf-code')).toBeVisible();
    const v = await auditSpacing({ fitsViewport: true, ignore: ['.sr-only'] });
    expect(v, formatViolations(v)).toEqual([]);
  });
});

test.describe('Refactor: move', () => {
  const MOVE = `/#/refactor/move?symbol=${encodeURIComponent(SYMBOL)}&to=${encodeURIComponent('services/ledger')}`;

  test('risk, callers and steps equal the plan tool; choosing a file shows its steps', async ({ page }) => {
    await page.goto(MOVE);
    await waitForSettled(page);
    const plan = await tool(page, 'plan', { symbol: SYMBOL });
    const risk = /Risk (\w+)/.exec(plan.result.summary)![1].toLowerCase();
    await expect(page.getByText(/^Risk of the move/).locator('..').locator('.rf-fig')).toHaveText(risk[0].toUpperCase() + risk.slice(1));
    const direct = Number(/(\d+) direct caller/.exec(plan.result.summary)![1]);
    await expect(page.getByText('Direct callers to update').locator('..').locator('.rf-fig')).toHaveText(String(direct));
    const steps = plan.result.items.filter((i: { kind: string }) => i.kind === 'plan_step');
    const paths = [...new Set(steps.map((s: { path?: string }) => s.path).filter(Boolean))];
    await expect(filesNav(page).locator('a.row-i')).toHaveCount(paths.length);
    await expect(page.getByText('The server does not preview the edited lines of a move.')).toBeVisible();
    await filesNav(page).getByRole('link', { name: /capture\.go/ }).click();
    await waitForSettled(page);
    await expect(page.getByRole('region', { name: 'Steps for the selected file' })).toContainText('Update direct caller Serve');
    await expect(byRoleName(page, 'button', 'Apply the move')).toBeDisabled();
    await expect(page.getByRole('button', { name: 'Save as patch' })).toHaveCount(0);
  });

  test('the form needs both fields', async ({ page }) => {
    await page.goto('/#/refactor/move');
    await waitForSettled(page);
    await page.getByRole('textbox', { name: 'Symbol to move' }).fill(SYMBOL);
    await byRoleName(page, 'button', 'Preview move').click();
    await expect(page.getByRole('alert').filter({ hasText: 'Type the folder to move it to.' })).toBeVisible();
    await page.getByRole('textbox', { name: 'Destination folder' }).fill('services/ledger');
    await page.getByRole('textbox', { name: 'Destination folder' }).press('Enter');
    await expect(filesNav(page)).toBeVisible();
  });

  test('passes the spacing audit at 1440x960', async ({ page, auditSpacing }) => {
    test.skip(page.viewportSize()?.width !== 1440, 'the audit runs at 1440x960');
    await page.goto(MOVE);
    await waitForSettled(page);
    const v = await auditSpacing({ fitsViewport: true, ignore: ['.sr-only'] });
    expect(v, formatViolations(v)).toEqual([]);
  });
});

test.describe('Refactor: apply a patch', () => {
  test('a pasted diff is checked in memory: compile errors and broken callers are the tool\'s, the diff is the pasted one', async ({ page }) => {
    await page.goto('/#/refactor/patch');
    await waitForSettled(page);
    await expect(page.getByRole('heading', { level: 2, name: 'Paste a diff to check it' })).toBeVisible();
    await page.getByRole('textbox', { name: 'Paste a unified diff' }).fill(DIFF);
    await byRoleName(page, 'button', 'Check patch').click();
    await expect(filesNav(page)).toBeVisible({ timeout: 30_000 }); // the type check of the patch takes seconds
    const answer = await tool(page, 'patch', { diff: DIFF });
    const errors = answer.result.items.filter((i: { kind: string }) => i.kind === 'compile_error');
    await expect(page.getByText('New compile errors').locator('..').locator('.rf-fig')).toHaveText(String(errors.length));
    await expect(page.getByText('What the checker found').locator('..').locator('.rf-fig')).toHaveText('Breaks the build');
    const patchFile = page.getByRole('region', { name: `Patch for ${DEF_FILE}` });
    await expect(patchFile.locator('.cl.del')).toContainText('Capture(ctx context.Context, id, key string)');
    await expect(patchFile.locator('.cl.add')).toContainText('CapturePayment(ctx context.Context, id, key string)');
    const errFiles = [...new Set(errors.map((e: { path: string }) => e.path))];
    await expect(filesNav(page).locator('a.row-i')).toHaveCount(1 + errFiles.length);
    await expect(filesNav(page).getByRole('link', { name: /capture\.go/ })).toContainText(/\d+ errors?/);
    await filesNav(page).getByRole('link', { name: /capture\.go/ }).click();
    await expect(page.getByRole('heading', { level: 2, name: /capture\.go/ })).toBeVisible();
    await expect(byRoleName(page, 'button', 'Apply the patch')).toBeDisabled();
  });

  test('empty text, and a text that is not a diff, say so in plain words', async ({ page }) => {
    await page.goto('/#/refactor/patch');
    await waitForSettled(page);
    await byRoleName(page, 'button', 'Check patch').click();
    await expect(page.getByRole('alert').filter({ hasText: 'Paste a unified diff first.' })).toBeVisible();
    await page.getByRole('textbox', { name: 'Paste a unified diff' }).fill('this is not a diff');
    await byRoleName(page, 'button', 'Check patch').click();
    await expect(page.getByRole('alert').filter({ hasText: 'The patch could not be checked.' })).toBeVisible();
  });

  test('passes the spacing audit at 1440x960', async ({ page, auditSpacing }) => {
    test.skip(page.viewportSize()?.width !== 1440, 'the audit runs at 1440x960');
    await page.goto('/#/refactor/patch');
    await waitForSettled(page);
    await page.getByRole('textbox', { name: 'Paste a unified diff' }).fill(DIFF);
    await byRoleName(page, 'button', 'Check patch').click();
    await expect(page.locator('.rf-code')).toBeVisible({ timeout: 30_000 });
    const v = await auditSpacing({ fitsViewport: true, ignore: ['.sr-only'] });
    expect(v, formatViolations(v)).toEqual([]);
  });
});
