// "Settled" means all of this holds at once, and keeps holding for a minimum stable window:
//   - the router has finished the navigation that is in the address bar (the app marks <body data-nav="idle"> and
//     data-nav-hash with the hash it rendered; a click that changed the hash but has not been handled yet is NOT settled),
//   - no skeleton or aria-busy region is visible,
//   - no fetch, script, stylesheet, font or image request is in flight (network idle),
//   - the DOM has stopped changing and the page has painted twice since the call.
// Pages that are not Studio (the self-test page) have no data-nav marker; the other rules still apply.

import type { Page } from '@playwright/test';
import { diagnosticsFor } from './diagnostics';

export interface SettleOptions {
  timeout?: number;
  /** DOM quiet period in ms. */
  quiet?: number;
  /** Minimum time, in ms, that every rule must hold without a break before the screen counts as settled. */
  stable?: number;
  /** Selector for loading placeholders (plan section 8: skeleton, never a spinner). */
  skeleton?: string;
}

const DEFAULT_SKELETON = '[data-skeleton], .skeleton, [aria-busy="true"]';

export async function waitForSettled(page: Page, options: SettleOptions = {}): Promise<void> {
  const { timeout = 15_000, quiet = 120, stable = 200, skeleton = DEFAULT_SKELETON } = options;
  const deadline = Date.now() + timeout;
  const diag = (() => {
    try {
      return diagnosticsFor(page);
    } catch {
      return undefined;
    }
  })();

  // Install a mutation watcher once per document.
  await page.evaluate(() => {
    const w = window as unknown as { __studioLastMutation?: number; __studioObs?: MutationObserver };
    if (w.__studioObs) return;
    w.__studioLastMutation = performance.now();
    w.__studioObs = new MutationObserver(() => {
      w.__studioLastMutation = performance.now();
    });
    w.__studioObs.observe(document, { subtree: true, childList: true, attributes: true, characterData: true });
  });

  // Let the click that just happened reach the app: hashchange, the router and the first repaint run after the call returns.
  await page.evaluate(() => new Promise<void>((r) => requestAnimationFrame(() => requestAnimationFrame(() => r()))));

  let okSince = 0;
  for (;;) {
    const state = await page.evaluate(
      ({ skeleton }) => {
        const w = window as unknown as { __studioLastMutation?: number };
        const skeletons = Array.from(document.querySelectorAll(skeleton)).filter((e) => (e as HTMLElement).getClientRects().length > 0).length;
        return {
          skeletons,
          sinceMutation: performance.now() - (w.__studioLastMutation ?? 0),
          fonts: document.fonts ? document.fonts.status : 'loaded',
          ready: document.readyState,
          // Studio marks its router state; a static page has none and passes this rule.
          routed: !document.body || document.body.dataset.nav === undefined || (document.body.dataset.nav === 'idle' && document.body.dataset.navHash === window.location.hash),
        };
      },
      { skeleton },
    );
    const pending = diag?.pendingCount ?? 0;
    const calm = state.routed && state.skeletons === 0 && pending === 0 && state.sinceMutation >= quiet && state.fonts === 'loaded' && state.ready === 'complete';
    if (!calm) okSince = 0;
    else if (!okSince) okSince = Date.now();
    else if (Date.now() - okSince >= stable) return;
    if (Date.now() > deadline) {
      throw new Error(
        `Screen did not settle in ${timeout} ms: routerIdle=${state.routed} skeletons=${state.skeletons} pendingRequests=${pending} ` +
          `msSinceLastDomChange=${Math.round(state.sinceMutation)} fonts=${state.fonts}`,
      );
    }
    await page.waitForTimeout(40);
  }
}
