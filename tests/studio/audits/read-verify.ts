// Read verification (plan 9.3): call the same tool the panel uses, then compare what is on screen
// with the answer: nothing missing, nothing extra, same order.
//
//   await expectPanelMatchesTool(page, page.getByRole('region', { name: 'Callers' }),
//     'callers', { symbol: 'Checkout.Pay' },
//     (answer) => ({ rows: answer.callers.map((c) => [c.name, `${c.file}:${c.line}`, gradeWord(c.confidence)]) }));
//
// Failure output for the private sandbox runs (STUDIO_TARGET=private) is counts and tool names only, never text.

import { Locator, Page, expect } from '@playwright/test';
import { IS_PRIVATE } from '../fixtures/env';

export interface ToolAnswer {
  tool?: string;
  text?: string;
  result?: unknown;
  is_error?: boolean;
}

/** What the panel must show. Each part is optional. */
export interface PanelExpectation {
  /** Ordered rows; each row is the ordered cell texts exactly as displayed (format numbers as the screen does). */
  rows?: string[][];
  /** Selector for the row elements inside the panel. Default: table body rows, then [role=row], then li. */
  rowSelector?: string;
  /** Selector for cells inside a row. Default: td, th, [role=cell], [role=gridcell], [data-cell]; else direct children. */
  cellSelector?: string;
  /** Column indexes to ignore (relative times, buttons). */
  ignoreColumns?: number[];
  /** Allow more rows on screen than expected (default false: nothing extra). */
  allowExtraRows?: boolean;
  /** Figures and labels that must appear in the panel as whole tokens. */
  figures?: Array<string | number>;
  /** "Showing n of N" check (plan section 8, truncated lists). */
  showing?: { shown: number; total: number };
  /** Notes the tool reported (for example what it could not see) that must be on screen word for word. */
  notices?: string[];
}

export type Mapper<A = any> = (answer: A, raw: ToolAnswer) => PanelExpectation;

export const norm = (s: string): string => s.replace(/[  ]/g, ' ').replace(/\s+/g, ' ').trim();
/** Thousands separators as the screen shows them for counts under a million. */
export const fmtInt = (n: number): string => n.toLocaleString('en-US');

/** POST /api/v1/tools/<name>. The same call the page makes. */
export async function callTool(page: Page, tool: string, args: Record<string, unknown> = {}): Promise<ToolAnswer & { answer: unknown }> {
  const base = new URL(page.url()).origin;
  const res = await page.request.post(`${base}/api/v1/tools/${tool}`, {
    data: args,
    headers: { 'content-type': 'application/json', origin: base },
  });
  if (!res.ok()) throw new Error(`tool ${tool} answered HTTP ${res.status()}`);
  const body = (await res.json()) as ToolAnswer;
  if (body.is_error) throw new Error(`tool ${tool} reported an error`);
  let answer: unknown = body.result;
  if (answer === undefined && typeof body.text === 'string') {
    try {
      answer = JSON.parse(body.text);
    } catch {
      answer = body.text;
    }
  }
  return { ...body, answer };
}

interface Extracted {
  rows: string[][];
  text: string;
}

async function extract(panel: Locator, exp: PanelExpectation): Promise<Extracted> {
  return panel.evaluate(
    (el, o) => {
      const clean = (s: string): string => s.replace(/[  ]/g, ' ').replace(/\s+/g, ' ').trim();
      let rowEls: Element[] = o.rowSelector ? Array.from(el.querySelectorAll(o.rowSelector)) : [];
      if (!o.rowSelector) {
        rowEls = Array.from(el.querySelectorAll('tbody tr'));
        if (!rowEls.length) rowEls = Array.from(el.querySelectorAll('[role="row"]')).filter((r) => !r.closest('thead') && r.getAttribute('aria-rowindex') !== '1');
        if (!rowEls.length) rowEls = Array.from(el.querySelectorAll('li, [role="listitem"]'));
      }
      const rows = rowEls.map((r) => {
        let cells: Element[] = Array.from(r.querySelectorAll(o.cellSelector || 'td, th, [role="cell"], [role="gridcell"], [data-cell]'));
        if (!cells.length) cells = Array.from(r.children);
        const texts = cells.length ? cells.map((c) => clean((c as HTMLElement).innerText || c.textContent || '')) : [clean((r as HTMLElement).innerText || '')];
        return o.ignore.length ? texts.filter((_, i) => !o.ignore.includes(i)) : texts;
      });
      return { rows, text: clean((el as HTMLElement).innerText || '') };
    },
    { rowSelector: exp.rowSelector, cellSelector: exp.cellSelector, ignore: exp.ignoreColumns ?? [] },
  );
}

const containsToken = (haystack: string, needle: string): boolean => {
  const n = norm(needle);
  const i = haystack.indexOf(n);
  if (i < 0) return false;
  // whole token: not glued to a letter or digit on either side (so "12" does not match "112")
  for (let at = i; at >= 0; at = haystack.indexOf(n, at + 1)) {
    const before = haystack[at - 1];
    const after = haystack[at + n.length];
    const wordChar = /[\p{L}\p{N}]/u;
    if ((!before || !wordChar.test(before) || !wordChar.test(n[0])) && (!after || !wordChar.test(after) || !wordChar.test(n[n.length - 1]))) return true;
  }
  return false;
};

export interface CompareReport {
  ok: boolean;
  problems: string[];
}

/** Pure comparison, exported so it can be unit-tested. */
export function compareExpectation(exp: PanelExpectation, got: Extracted, redact = IS_PRIVATE): CompareReport {
  const problems: string[] = [];
  const show = (s: string): string => (redact ? `(${s.length} chars)` : JSON.stringify(s));

  if (exp.rows) {
    const want = exp.rows.map((r) => r.map(norm));
    const have = got.rows;
    const key = (r: string[]): string => r.join('␟');
    const haveKeys = have.map(key);
    const wantKeys = want.map(key);
    const missing = wantKeys.filter((k) => !haveKeys.includes(k));
    const extra = haveKeys.filter((k) => !wantKeys.includes(k));
    if (missing.length) problems.push(`missing ${missing.length} of ${want.length} rows${redact ? '' : ': ' + missing.slice(0, 3).map((k) => show(k.replace(/␟/g, ' | '))).join('; ')}`);
    if (extra.length && !exp.allowExtraRows) problems.push(`${extra.length} extra rows on screen${redact ? '' : ': ' + extra.slice(0, 3).map((k) => show(k.replace(/␟/g, ' | '))).join('; ')}`);
    if (!missing.length && (!extra.length || exp.allowExtraRows)) {
      const onScreen = haveKeys.filter((k) => wantKeys.includes(k));
      const wantOrder = wantKeys.filter((k) => onScreen.includes(k));
      const firstDiff = onScreen.findIndex((k, i) => k !== wantOrder[i]);
      if (firstDiff >= 0) problems.push(`order differs from the tool answer, first at row ${firstDiff + 1}`);
    }
  }
  for (const f of exp.figures ?? []) {
    if (!containsToken(got.text, String(f))) problems.push(`figure or label not on screen ${show(String(f))}`);
  }
  if (exp.showing) {
    const want = `Showing ${fmtInt(exp.showing.shown)} of ${fmtInt(exp.showing.total)}`;
    if (!got.text.includes(want)) problems.push(`"Showing n of N" text missing; expected ${redact ? 'n=' + exp.showing.shown + ' N=' + exp.showing.total : want}`);
  }
  for (const n of exp.notices ?? []) {
    if (!got.text.includes(norm(n))) problems.push(`tool note not shown word for word ${show(n)}`);
  }
  return { ok: problems.length === 0, problems };
}

/**
 * Calls `tool` with `args`, maps the answer to the expected on-screen content, and compares it
 * with `panel`. Fails with a list of what is missing, extra or out of order.
 */
export async function expectPanelMatchesTool<A = any>(
  page: Page,
  panel: Locator,
  tool: string,
  args: Record<string, unknown>,
  mapper: Mapper<A>,
): Promise<PanelExpectation> {
  const raw = await callTool(page, tool, args);
  const exp = mapper(raw.answer as A, raw);
  await expect(panel, `panel for tool ${tool} should be visible`).toBeVisible();
  const got = await extract(panel, exp);
  const report = compareExpectation(exp, got);
  expect(report.problems, `panel does not match tool "${tool}": ${report.problems.length} problem(s)\n  ${report.problems.join('\n  ')}`).toEqual([]);
  return exp;
}
