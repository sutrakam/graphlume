import type { Page } from '@playwright/test';

/** Asks the graph tool (read-only SQL) directly and returns its rows as objects. */
export async function graphRows(page: Page, query: string): Promise<Record<string, unknown>[]> {
  return page.evaluate(async (q) => {
    const r = await fetch('/api/v1/tools/graph', { method: 'POST', headers: { 'content-type': 'application/json' }, body: JSON.stringify({ query: q, limit: 200 }) });
    const a = await r.json();
    const body = a.result ?? a.structuredContent ?? a;
    if (!body.rows) throw new Error('the graph tool returned no rows: ' + JSON.stringify(a).slice(0, 900));
    const cols: string[] = body.columns ?? [];
    return body.rows.map((row: unknown[]) => Object.fromEntries(cols.map((c, i) => [c, row[i]])));
  }, query.replace(/\s+/g, ' '));
}

export const LATEST_RUN = "(SELECT max(id) FROM index_runs WHERE status IN ('ready','degraded'))";
