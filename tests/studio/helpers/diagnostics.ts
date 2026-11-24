// Collects console errors, page errors, CSP violations and failed requests for a page, and
// tracks in-flight requests so "settled" can mean "no pending fetch".

import type { Page, Request, Response } from '@playwright/test';
import { IS_PRIVATE } from '../fixtures/env';

export interface Problem {
  kind: 'console' | 'pageerror' | 'csp' | 'requestfailed' | 'http';
  /** Text. For the private sandbox runs only the kind, method, path and status are kept. */
  text: string;
}

export interface DiagnosticsOptions {
  /** HTTP statuses that are by design, e.g. 404 for an unregistered tool: [{ url: /tools\/vulns/, status: 404 }]. */
  allowResponses?: Array<{ url: RegExp; status?: number }>;
  /** Console messages that are acceptable. */
  allowConsole?: RegExp[];
  /** Requests cancelled by leaving a screen are by design (plan 5.1). Default true. */
  ignoreAborted?: boolean;
  /** Keep message text out of the problem list (default: true for the private sandbox). */
  redact?: boolean;
}

export class Diagnostics {
  readonly problems: Problem[] = [];
  private pending = new Set<Request>();
  private cspCursor = 0;
  private opts: Required<Omit<DiagnosticsOptions, 'allowResponses' | 'allowConsole'>> &
    Pick<DiagnosticsOptions, 'allowResponses' | 'allowConsole'>;

  constructor(
    private page: Page,
    options: DiagnosticsOptions = {},
  ) {
    this.opts = { ignoreAborted: true, redact: IS_PRIVATE, ...options };
    page.on('console', (m) => {
      if (m.type() !== 'error') return;
      const text = m.text();
      if (this.opts.allowConsole?.some((re) => re.test(text))) return;
      // The browser logs every failed resource as a console error; failed requests are reported
      // on their own with method and path, so skip the duplicate.
      if (/^Failed to load resource/.test(text)) return;
      this.add('console', text);
    });
    page.on('pageerror', (e) => this.add('pageerror', e.message));
    page.on('request', (r) => this.pending.add(r));
    page.on('requestfinished', (r) => this.pending.delete(r));
    page.on('requestfailed', (r) => {
      this.pending.delete(r);
      const err = r.failure()?.errorText || 'failed';
      if (this.opts.ignoreAborted && /ERR_ABORTED|cancel/i.test(err)) return;
      this.add('requestfailed', `${r.method()} ${this.path(r.url())} ${err}`);
    });
    page.on('response', (r: Response) => {
      if (r.status() < 400) return;
      const url = r.url();
      if (this.opts.allowResponses?.some((a) => a.url.test(url) && (a.status === undefined || a.status === r.status()))) return;
      this.add('http', `${r.request().method()} ${this.path(url)} -> ${r.status()}`);
    });
    // CSP violations are DOM events, not always console errors.
    void page.addInitScript(() => {
      (window as unknown as { __cspViolations: string[] }).__cspViolations = [];
      document.addEventListener('securitypolicyviolation', (e) => {
        (window as unknown as { __cspViolations: string[] }).__cspViolations.push(`${e.violatedDirective} ${e.blockedURI}`);
      });
    });
  }

  private path(url: string): string {
    try {
      return new URL(url).pathname;
    } catch {
      return url;
    }
  }

  private add(kind: Problem['kind'], text: string): void {
    this.problems.push({ kind, text: this.opts.redact && (kind === 'console' || kind === 'pageerror') ? `(${text.length} chars)` : text });
  }

  /** Requests currently in flight (excludes long-lived streams that never finish). */
  get pendingCount(): number {
    let n = 0;
    for (const r of this.pending) {
      const t = r.resourceType();
      if (t === 'fetch' || t === 'xhr' || t === 'script' || t === 'stylesheet' || t === 'font' || t === 'image') n++;
    }
    return n;
  }

  async collectCsp(): Promise<void> {
    let list: string[] = [];
    try {
      list = await this.page.evaluate(() => (window as unknown as { __cspViolations?: string[] }).__cspViolations || []);
    } catch {
      return; // page closed or navigating
    }
    for (const v of list.slice(this.cspCursor)) this.problems.push({ kind: 'csp', text: v });
    this.cspCursor = list.length;
  }

  summary(): string {
    const by: Record<string, number> = {};
    for (const p of this.problems) by[p.kind] = (by[p.kind] || 0) + 1;
    const head = Object.entries(by)
      .map(([k, n]) => `${k}: ${n}`)
      .join(', ');
    return `${head}\n` + this.problems.slice(0, 15).map((p) => `  [${p.kind}] ${p.text}`).join('\n');
  }

  /** Throws when any console error, page error, CSP violation, failed request or HTTP >= 400 was seen. */
  async assertClean(): Promise<void> {
    await this.collectCsp();
    if (this.problems.length) throw new Error(`Page problems (${this.summary()})`);
  }

  /** Forgets what was seen so far (after a failure the test expected on purpose). */
  async clear(): Promise<void> {
    await this.collectCsp();
    this.problems.length = 0;
  }
}

const registry = new WeakMap<Page, Diagnostics>();

export function attachDiagnostics(page: Page, options?: DiagnosticsOptions): Diagnostics {
  const d = new Diagnostics(page, options);
  registry.set(page, d);
  return d;
}

export function diagnosticsFor(page: Page): Diagnostics {
  const d = registry.get(page);
  if (!d) throw new Error('No diagnostics attached to this page; use the `page` fixture from fixtures/index.');
  return d;
}
