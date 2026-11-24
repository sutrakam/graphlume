// Fake tool answers and the Studio CSP, used only when the server fixture serves the self-test page.

export const SELFTEST_CSP = "default-src 'none'; script-src 'self'; style-src 'self'; font-src 'self'; img-src 'self' data:; connect-src 'self'";

export const SELFTEST_CALLERS = [
  { name: 'Checkout.Capture', file: 'services/checkout-api/capture.go', line: 42, confidence: 'Exact' },
  { name: 'Webhook.Retry', file: 'services/checkout-api/webhook.go', line: 118, confidence: 'High' },
  { name: 'Ledger.Post', file: 'services/ledger/post.go', line: 7, confidence: 'Medium' },
];

export const SELFTEST_TOOLS: Record<string, (args: Record<string, unknown>) => unknown> = {
  callers: () => ({ callers: SELFTEST_CALLERS, total: SELFTEST_CALLERS.length }),
};
