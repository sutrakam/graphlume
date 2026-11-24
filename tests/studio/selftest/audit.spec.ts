// Proves the spacing audit: the good self-test screens pass with zero violations, and the
// deliberately bad page is caught by every rule.

import { expect, test } from '../fixtures';
import { SELFTEST_DIR } from '../fixtures/env';
import { formatViolations } from '../audits/spacing-audit';
import { waitForSettled } from '../helpers';

test.use({ staticRoot: SELFTEST_DIR });

for (const route of ['/', '/graph', '/graph?lens=functions', '/symbol']) {
  test(`good screen #${route} has no spacing violations`, async ({ page, auditSpacing }) => {
    await page.goto('/#' + route);
    await waitForSettled(page);
    const v = await auditSpacing({ fitsViewport: false });
    expect(v, formatViolations(v)).toEqual([]);
  });
}

const EXPECTED_RULES = [
  'spacing-scale', 'page-padding', 'page-gap', 'card-padding', 'card-header-height', 'row-height', 'table-cell',
  'button-height', 'tab-height', 'sibling-cards', 'text-clipped', 'card-overflow', 'page-clipped', 'inline-style', 'colour',
];

test.describe('deliberately bad page', () => {
  // The page has a style="" attribute, which the CSP refuses and logs; that is expected here.
  test.use({ diagOptions: { allowConsole: [/Content Security Policy|inline style/i] } });

  test('every rule of the audit catches something', async ({ page, auditSpacing, diag }) => {
    await page.goto('/bad.html');
    await waitForSettled(page);
    const v = await auditSpacing();
    const rules = new Set(v.map((x) => x.rule));
    for (const r of EXPECTED_RULES) expect(rules, `rule ${r} should fire.\n${formatViolations(v, 80)}`).toContain(r);

    // Specific measurements, not just "something".
    const find = (rule: string, text: RegExp) => v.find((x) => x.rule === rule && text.test(x.message + ' ' + (x.actual ?? '')));
    expect(find('page-padding', /padding-top/)?.actual).toBe('20px');
    expect(find('card-header-height', /header/)?.actual).toBe('52.0px');
    expect(find('row-height', /row/)?.actual).toBe('56.0px');
    expect(find('button-height', /button/)?.expected).toBe('32px');
    expect(find('tab-height', /tab/)?.actual).toBe('44.0px');
    expect(find('colour', /rgb\(18, 52, 86\)/), 'off-token text colour #123456').toBeTruthy();
    expect(find('colour', /rgb\(255, 0, 170\)/), 'off-token background #FF00AA').toBeTruthy();
    expect(find('inline-style', /served HTML/), 'inline style found in the served markup').toBeTruthy();

    // The browser also reported the CSP refusal, and the diagnostics saw it.
    await diag.collectCsp();
    await diag.clear();
  });

  test('hidden things are skipped, but the same mistake in view is still caught', async ({ page, auditSpacing, diag }) => {
    await page.goto('/bad.html');
    await waitForSettled(page);
    const v = await auditSpacing();
    const selectors = v.map((x) => x.selector).join('\n');
    expect(selectors, 'a .sr-only element is not audited').not.toContain('skewed');
    expect(selectors, 'a visually hidden table caption is not audited').not.toContain('caption');
    expect(selectors, 'the content of a closed <details> is not audited').not.toContain('closed-inner');
    expect(v.find((x) => x.rule === 'spacing-scale' && x.selector.includes('open-inner')), 'the same margin in an open <details> is a violation').toBeTruthy();
    expect(v.find((x) => x.rule === 'spacing-scale' && /margin/.test(x.message)), 'real violations are still reported').toBeTruthy();
    await diag.clear();
  });

  test('the audit output holds selectors and measurements, never page text', async ({ page, auditSpacing, diag }) => {
    await page.goto('/bad.html');
    const v = await auditSpacing();
    const blob = JSON.stringify(v);
    expect(blob).not.toContain('Taller card in the same row');
    expect(blob).not.toContain('far too long');
    await diag.clear();
  });
});
