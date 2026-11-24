// The `test` and `expect` every Studio spec imports.
//
//   import { test, expect } from '../fixtures';
//
// Adds to Playwright's own fixtures:
//   page            fails the test on any console error, page error, CSP violation, failed request or HTTP >= 400
//   diag            the Diagnostics for that page (read problems, clear them, allow expected 404s)
//   diagOptions     test.use({ diagOptions: { allowResponses: [...] } }) for by-design failures
//   auditSpacing()  the spacing audit (audits/spacing-audit.ts) bound to the page; returns violations
//   studio          worker-scoped server info: baseURL, project, outDir, target
//
// Every test made with this `test` starts the server (its baseURL needs it). A test that needs no
// browser or server should use `test` from '@playwright/test' directly.

import { expect } from '@playwright/test';
import { runSpacingAudit, AuditOptions, Violation } from '../audits/spacing-audit';
import { Diagnostics, DiagnosticsOptions, attachDiagnostics, diagnosticsFor } from '../helpers/diagnostics';
import { serverTest } from './server';

type AuditFn = (options?: AuditOptions) => Promise<Violation[]>;

export const test = serverTest.extend<{ diagOptions: DiagnosticsOptions; diag: Diagnostics; auditSpacing: AuditFn }>({
  diagOptions: [{}, { option: true }],

  page: async ({ page, diagOptions }, use) => {
    const d = attachDiagnostics(page, diagOptions);
    await use(page);
    if (!page.isClosed()) await d.assertClean();
    else if (d.problems.length) throw new Error(`Page problems (${d.summary()})`);
  },

  diag: async ({ page }, use) => {
    await use(diagnosticsFor(page));
  },

  auditSpacing: async ({ page }, use, testInfo) => {
    await use(async (options?: AuditOptions) => {
      const v = await runSpacingAudit(page, options);
      if (v.length) {
        await testInfo.attach('spacing-violations.json', { body: JSON.stringify(v, null, 2), contentType: 'application/json' });
      }
      return v;
    });
  },
});

export { expect };
export type { Violation, AuditOptions };
