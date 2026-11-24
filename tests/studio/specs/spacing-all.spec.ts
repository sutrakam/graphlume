// One spacing audit over EVERY screen and tab at 1440x960 (plan 9.5). Each screen's own spec audits its states; this one is
// the safety net that fails when a shared stylesheet change breaks a screen nobody was looking at.
import { test, expect } from '../fixtures';
import { formatViolations } from '../audits/spacing-audit';
import { waitForSettled } from '../helpers';

const ROUTES = [
  '/', '/graph', '/folders', '/symbol/PaymentService.Capture', '/data', '/data?tab=tables', '/data?tab=events', '/data?tab=config',
  '/tour', '/health', '/pack', '/refactor/rename', '/refactor/move', '/refactor/patch', '/prs/HEAD~4..HEAD', '/rules', '/services',
  '/deps/advisories', '/deps/packages', '/deps/licenses', '/people', '/agents?tab=activity', '/agents?tab=savings', '/agents?tab=setup',
  '/admin/tokens', '/admin/audit', '/setup/languages', '/setup/tools', '/setup/index', '/setup/agents', '/setup/check',
  '/settings/indexing', '/settings/notifications', '/settings/connections', '/help', '/_gallery',
];

test.describe('spacing audit, every screen', () => {
  // A screen may answer 404/5xx for a tool this server lacks; that is each screen spec's business, not this audit's.
  test.use({ diagOptions: { allowResponses: [{ url: /\/api\//, status: undefined }] } });

  for (const route of ROUTES) {
    test(`#${route}`, async ({ page, auditSpacing }) => {
      test.skip(page.viewportSize()?.width !== 1440, 'the audit runs at 1440x960');
      await page.goto('/#' + route);
      await waitForSettled(page, { timeout: 30_000 });
      const v = await auditSpacing();
      expect(v, formatViolations(v)).toEqual([]);
    });
  }
});
