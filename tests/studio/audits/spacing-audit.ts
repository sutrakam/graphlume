// Spacing and visual-system audit (plan section 9.5). Runs inside the page, returns violations.
//
//   const violations = await runSpacingAudit(page);          // plain call
//   const violations = await auditSpacing();                  // as a fixture (see fixtures/index.ts)
//
// Rules (rule ids in brackets):
//   [spacing-scale]       any padding, margin, gap, row-gap, column-gap not in 0/4/8/12/16/24/32 px (borders excepted;
//                         a negative margin is fine when its size is on the scale, or 1 px for a border overlap)
//   [page-padding]        .page padding is not 24 on all sides
//   [page-gap]            measured gap between .page's visible children is not 16
//   [card-padding]        .card padding is not 16 (or 0 with a 16-padded body wrapper)
//   [card-header-height]  card header is not 48 tall
//   [row-height]          list row is not 48 (dense 40)
//   [table-cell]          cell padding is not 8/16 (dense 4/16) or cell height is not 48 (dense 40)
//   [button-height]       button is not 32 (small 28; wide 36 as the mock draws it)
//   [tab-height]          tab is not 40
//   [segment-height]      segmented control item is not 28
//   [sibling-cards]       cards in one row differ in height or in top/bottom edge (opt out: data-height-reason="...")
//   [text-clipped]        overflow:hidden text that is cut without an ellipsis
//   [card-overflow]       an element sticks out of its card, or the card clips its content
//   [page-clipped]        .page hides content that runs past it
//   [content-below-viewport] / [content-ends-early]   only with fitsViewport: true
//   [inline-style]        a style="" attribute in the served markup, or in the DOM with a non-computed property
//   [colour]              a computed colour that is not a token (palette read from :root custom properties)
//   [radius] / [font-size] only when the stylesheet defines radius or font-size tokens
//
// Not audited, because they have no visible box a person could measure: `.sr-only` elements and visually-hidden table captions
// (1 px, clipped), the content of a closed <details> (its <summary> is audited), and anything with no layout box at all.
// Every other rule applies to everything else.
//
// Output never contains element text, only selectors and measurements, so it is safe for the private sandbox runs.

import type { Page } from '@playwright/test';

export const SPACING_SCALE = [0, 4, 8, 12, 16, 24, 32] as const;

export interface Selectors {
  page: string;
  card: string;
  /** Wrapper inside a card that carries the 16 px body padding. */
  cardBody: string;
  cardHeader: string;
  listRow: string;
  denseRow: string;
  table: string;
  denseTable: string;
  button: string;
  smallButton: string;
  wideButton: string;
  tab: string;
  segment: string;
}

/** Class names of the mock's studio.css. Override per project if Studio names them differently. */
export const DEFAULT_SELECTORS: Selectors = {
  page: '.page',
  card: '.card',
  cardBody: '.pad',
  cardHeader: '.card-h',
  listRow: '.row-i:not(.tight)',
  denseRow: '.row-i.tight, .trow',
  table: 'table.tbl, table',
  denseTable: 'table.dense, .dense > table, .tbl.dense',
  button: '.btn',
  smallButton: '.btn.sm',
  wideButton: '.btn.wide',
  tab: '.tabs > *',
  segment: '.seg > *',
};

export interface AuditOptions {
  /** Root to audit. Default: the whole document body. */
  scope?: string;
  selectors?: Partial<Selectors>;
  /** Selectors whose subtrees are skipped (menus, third-party widgets). */
  ignore?: string[];
  /** Screens the mock fits in one view: also check content-below-viewport and content-ends-early. */
  fitsViewport?: boolean;
  /** Extra allowed colours (CSS colour strings) beyond the :root tokens. */
  extraColors?: string[];
  /** Inline style properties allowed when set from script (computed values). */
  allowedInlineProps?: string[];
  /** Skip the check of the raw HTML served at the page URL. */
  skipMarkupCheck?: boolean;
  /** Stop collecting a rule after this many violations (default 200). */
  maxPerRule?: number;
}

export interface Violation {
  rule: string;
  selector: string;
  message: string;
  expected?: string;
  actual?: string;
}

const DEFAULT_INLINE_ALLOWED = [
  '--*', 'width', 'height', 'min-width', 'min-height', 'max-width', 'max-height', 'left', 'top', 'right', 'bottom',
  'inset', 'transform', 'flex-basis', 'grid-template-columns', 'grid-template-rows', 'grid-column', 'grid-row',
  'stroke-dasharray', 'stroke-dashoffset', 'opacity', 'display',
];

interface PageArg {
  scope: string;
  sel: Selectors;
  ignore: string[];
  fitsViewport: boolean;
  extraColors: string[];
  allowedInline: string[];
  scale: number[];
  max: number;
}

/** Audits the current page. Safe to call repeatedly. */
export async function runSpacingAudit(page: Page, options: AuditOptions = {}): Promise<Violation[]> {
  const arg: PageArg = {
    scope: options.scope ?? 'body',
    sel: { ...DEFAULT_SELECTORS, ...options.selectors },
    ignore: options.ignore ?? [],
    fitsViewport: options.fitsViewport ?? false,
    extraColors: options.extraColors ?? [],
    allowedInline: options.allowedInlineProps ?? DEFAULT_INLINE_ALLOWED,
    scale: [...SPACING_SCALE],
    max: options.maxPerRule ?? 200,
  };

  const out: Violation[] = await page.evaluate(auditInPage, arg);

  if (!options.skipMarkupCheck) {
    // The markup as served, before script runs: the CSP forbids style="" and <style>, so none may be present.
    try {
      const res = await page.request.get(page.url().split('#')[0], { headers: { accept: 'text/html' } });
      const type = res.headers()['content-type'] || '';
      if (res.ok() && type.includes('html')) {
        const html = await res.text();
        const attrs = html.match(/<[a-zA-Z][^>]*\sstyle\s*=\s*["'][^"']*["'][^>]*>/g) || [];
        const blocks = html.match(/<style[\s>]/gi) || [];
        for (const a of attrs.slice(0, arg.max)) {
          const tag = /^<([a-zA-Z0-9-]+)/.exec(a)?.[1] ?? '?';
          out.push({ rule: 'inline-style', selector: `<${tag}> in served markup`, message: 'style="" attribute in the served HTML (blocked by the CSP)', actual: String(a.length) + ' chars' });
        }
        if (blocks.length) out.push({ rule: 'inline-style', selector: '<style> in served markup', message: '<style> block in the served HTML (blocked by the CSP)', actual: String(blocks.length) });
      }
    } catch {
      /* page without a fetchable URL (about:blank, setContent) */
    }
  }
  return out;
}

export function formatViolations(v: Violation[], limit = 40): string {
  if (!v.length) return 'no spacing violations';
  const by: Record<string, number> = {};
  for (const x of v) by[x.rule] = (by[x.rule] || 0) + 1;
  const head = Object.entries(by)
    .map(([r, n]) => `${r} x${n}`)
    .join(', ');
  const lines = v.slice(0, limit).map((x) => `  [${x.rule}] ${x.selector}: ${x.message}${x.expected ? ` (expected ${x.expected}, got ${x.actual})` : x.actual ? ` (${x.actual})` : ''}`);
  return `${v.length} violation(s): ${head}\n${lines.join('\n')}${v.length > limit ? `\n  ... and ${v.length - limit} more` : ''}`;
}

// ---------------------------------------------------------------------------------------------
// Everything below runs in the browser. It must stay self-contained (no imports, no closures).
// ---------------------------------------------------------------------------------------------
function auditInPage(arg: PageArg): Violation[] {
  const out: Violation[] = [];
  const counts: Record<string, number> = {};
  const seen = new Set<string>();

  const add = (rule: string, el: Element | string, message: string, expected?: string, actual?: string): void => {
    counts[rule] = (counts[rule] || 0) + 1;
    if (counts[rule] > arg.max) return;
    const selector = typeof el === 'string' ? el : pathOf(el);
    const key = rule + '|' + selector + '|' + message + '|' + (actual ?? '');
    if (seen.has(key)) return;
    seen.add(key);
    out.push({ rule, selector, message, expected, actual });
  };

  const pathOf = (el: Element): string => {
    const parts: string[] = [];
    let cur: Element | null = el;
    for (let i = 0; cur && cur !== document.body && i < 4; i++) {
      let s = cur.tagName.toLowerCase();
      if (cur.id) s += '#' + cur.id;
      const cls = (cur.getAttribute('class') || '').split(/\s+/).filter(Boolean).slice(0, 3);
      if (cls.length) s += '.' + cls.join('.');
      const parent: Element | null = cur.parentElement;
      if (parent) {
        const sibs = Array.from(parent.children).filter((c) => c.tagName === cur!.tagName);
        if (sibs.length > 1) s += ':nth-of-type(' + (sibs.indexOf(cur) + 1) + ')';
      }
      parts.unshift(s);
      cur = parent;
    }
    return parts.join(' > ');
  };

  const num = (v: string): number => parseFloat(v) || 0;
  const near = (a: number, b: number, tol = 0.6): boolean => Math.abs(a - b) <= tol;
  const cs = (el: Element): CSSStyleDeclaration => getComputedStyle(el);
  const isSvgInner = (el: Element): boolean => el.namespaceURI === 'http://www.w3.org/2000/svg' && el.tagName.toLowerCase() !== 'svg';

  const root = document.querySelector(arg.scope);
  if (!root) {
    add('audit', arg.scope, 'scope selector matched nothing');
    return out;
  }
  const ignored = (el: Element): boolean => arg.ignore.some((s) => el.closest(s));
  const visible = (el: Element): boolean => {
    if (el.getClientRects().length === 0) return false;
    const c = cs(el);
    return c.visibility !== 'hidden' && c.display !== 'contents';
  };
  // Visually hidden on purpose: .sr-only, and a table caption (or any other element) that is a clipped 1 px box.
  const hiddenRoots = Array.from(root.querySelectorAll('.sr-only, caption, [class*="visually-hidden"]')).filter((el) => {
    if (el.matches('.sr-only, [class*="visually-hidden"]')) return true;
    const r = el.getBoundingClientRect();
    const c = cs(el);
    return c.position === 'absolute' && r.width <= 1 && r.height <= 1;
  });
  // Content of a closed <details> (everything except its own <summary>).
  const inClosedDetails = (el: Element): boolean => {
    for (let p = el.parentElement; p; p = p.parentElement) {
      if (p.tagName !== 'DETAILS' || (p as HTMLDetailsElement).open) continue;
      const summary = Array.from(p.children).find((k) => k.tagName === 'SUMMARY');
      if (!summary || (summary !== el && !summary.contains(el))) return true;
    }
    return false;
  };
  const notAudited = (el: Element): boolean => hiddenRoots.some((r) => r === el || r.contains(el)) || inClosedDetails(el);
  const all: Element[] = [root, ...Array.from(root.querySelectorAll('*'))].filter((el) => {
    const t = el.tagName.toLowerCase();
    if (t === 'script' || t === 'style' || t === 'head') return false;
    if (notAudited(el)) return false;
    return visible(el) && !ignored(el);
  });
  const q = (selector: string): Element[] => all.filter((el) => el.matches(selector));

  // ---- spacing-scale -----------------------------------------------------------------------
  const scale = new Set(arg.scale);
  const props = ['padding-top', 'padding-right', 'padding-bottom', 'padding-left', 'margin-top', 'margin-right', 'margin-bottom', 'margin-left', 'row-gap', 'column-gap'];
  for (const el of all) {
    if (isSvgInner(el)) continue;
    const c = cs(el);
    for (const p of props) {
      const raw = c.getPropertyValue(p);
      if (raw === 'normal' || raw === '' || raw === 'auto') continue;
      if (p.startsWith('margin')) {
        try {
          const m = (el as HTMLElement).computedStyleMap?.().get(p);
          if (m && String(m) === 'auto') continue; // auto margins centre things; their used size is not a token
        } catch {
          /* no computedStyleMap */
        }
      }
      const v = num(raw);
      if (scale.has(v)) continue;
      if (p.startsWith('margin') && v < 0 && (scale.has(-v) || v === -1)) continue;
      add('spacing-scale', el, p + ' is not on the 0/4/8/12/16/24/32 scale', 'one of 0,4,8,12,16,24,32', raw);
    }
  }

  // ---- page --------------------------------------------------------------------------------
  for (const pg of q(arg.sel.page)) {
    const c = cs(pg);
    for (const p of ['padding-top', 'padding-right', 'padding-bottom', 'padding-left']) {
      if (!near(num(c.getPropertyValue(p)), 24)) add('page-padding', pg, p + ' of the page', '24px', c.getPropertyValue(p));
    }
    const kids = Array.from(pg.children).filter((k) => visible(k) && cs(k).position !== 'absolute' && cs(k).position !== 'fixed') as HTMLElement[];
    const isRow = (c.display === 'flex' || c.display === 'inline-flex') && c.flexDirection.startsWith('row');
    for (let i = 1; i < kids.length; i++) {
      const a = kids[i - 1].getBoundingClientRect();
      const b = kids[i].getBoundingClientRect();
      const gap = isRow ? b.left - a.right : b.top - a.bottom;
      if (!near(gap, 16)) add('page-gap', kids[i], 'gap between this block and the one before it', '16px', gap.toFixed(1) + 'px');
    }
    if (c.overflowY === 'hidden' || c.overflowY === 'clip') {
      if (pg.scrollHeight > pg.clientHeight + 1) add('page-clipped', pg, 'content runs past the page and is hidden, not scrollable', undefined, `${pg.scrollHeight - pg.clientHeight}px hidden`);
    }
    if (arg.fitsViewport) {
      const r = pg.getBoundingClientRect();
      if (r.bottom > window.innerHeight + 1 || pg.scrollHeight > pg.clientHeight + 1) add('content-below-viewport', pg, 'content runs below the viewport', `<= ${window.innerHeight}px`, r.bottom.toFixed(0) + 'px');
      const last = kids[kids.length - 1];
      if (last && !pg.querySelector('[data-pinned-footer]')) {
        const free = r.bottom - num(c.paddingBottom) - last.getBoundingClientRect().bottom;
        if (free > 24) add('content-ends-early', pg, 'content ends above the bottom of the page without a pinned footer', '<= 24px', free.toFixed(0) + 'px');
      }
    }
  }

  // ---- cards -------------------------------------------------------------------------------
  const cards = q(arg.sel.card);
  for (const card of cards) {
    const c = cs(card);
    const pads = ['padding-top', 'padding-right', 'padding-bottom', 'padding-left'].map((p) => num(c.getPropertyValue(p)));
    const all16 = pads.every((v) => near(v, 16));
    const all0 = pads.every((v) => near(v, 0));
    if (!all16 && !all0) add('card-padding', card, 'card padding', '16px on every side', pads.join('/') + 'px');
    if (all0) {
      for (const b of Array.from(card.children).filter((k) => k.matches(arg.sel.cardBody))) {
        const bp = cs(b);
        const v = ['padding-top', 'padding-right', 'padding-bottom', 'padding-left'].map((p) => num(bp.getPropertyValue(p)));
        if (!v.every((x) => near(x, 16))) add('card-padding', b, 'card body padding', '16px on every side', v.join('/') + 'px');
      }
    }
    if (c.overflowX !== 'visible' || c.overflowY !== 'visible') {
      if (card.scrollWidth > card.clientWidth + 1 || card.scrollHeight > card.clientHeight + 1) {
        add('card-overflow', card, 'card clips its content', undefined, `${card.scrollWidth - card.clientWidth}px wide, ${card.scrollHeight - card.clientHeight}px tall`);
      }
    }
    // Elements that stick out of the card.
    const cr = card.getBoundingClientRect();
    for (const d of Array.from(card.querySelectorAll('*'))) {
      if (isSvgInner(d) || !visible(d) || ignored(d) || notAudited(d)) continue;
      const dc = cs(d);
      if (dc.position === 'fixed') continue;
      if (d.closest('[popover], [role="menu"], [role="listbox"], [role="tooltip"], [role="dialog"], [data-overlay]')) continue;
      let clipped = false;
      for (let p = d.parentElement; p && p !== card; p = p.parentElement) {
        const pc = cs(p);
        if (pc.overflowX !== 'visible' || pc.overflowY !== 'visible') {
          clipped = true;
          break;
        }
      }
      if (clipped) continue;
      const r = d.getBoundingClientRect();
      if (r.width <= 1 || r.height <= 1) continue;
      if (r.left < cr.left - 1 || r.right > cr.right + 1 || r.top < cr.top - 1 || r.bottom > cr.bottom + 1) {
        add('card-overflow', d, 'element sticks out of its card', 'inside the card', `${Math.max(0, cr.left - r.left, r.right - cr.right, cr.top - r.top, r.bottom - cr.bottom).toFixed(1)}px outside`);
      }
    }
  }
  for (const h of q(arg.sel.cardHeader)) {
    const h0 = h.getBoundingClientRect().height;
    if (!near(h0, 48)) add('card-header-height', h, 'card header height', '48px', h0.toFixed(1) + 'px');
  }

  // ---- sibling cards in a row --------------------------------------------------------------
  const byParent = new Map<Element, Element[]>();
  for (const card of cards) {
    if (!card.parentElement) continue;
    const list = byParent.get(card.parentElement) || [];
    list.push(card);
    byParent.set(card.parentElement, list);
  }
  for (const list of byParent.values()) {
    if (list.length < 2) continue;
    const used = new Set<Element>();
    for (const a of list) {
      if (used.has(a)) continue;
      const ar = a.getBoundingClientRect();
      const row = list.filter((b) => {
        const br = b.getBoundingClientRect();
        const overlap = Math.min(ar.bottom, br.bottom) - Math.max(ar.top, br.top);
        return overlap > 0.5 * Math.min(ar.height, br.height) && (br.left >= ar.right - 1 || br.right <= ar.left + 1 || b === a);
      });
      row.forEach((b) => used.add(b));
      if (row.length < 2) continue;
      const first = row[0].getBoundingClientRect();
      for (const b of row.slice(1)) {
        if (b.hasAttribute('data-height-reason') || row[0].hasAttribute('data-height-reason')) continue;
        const br = b.getBoundingClientRect();
        if (!near(br.top, first.top, 1) || !near(br.bottom, first.bottom, 1)) {
          add('sibling-cards', b, 'cards in one row differ in top/bottom edge or height (add data-height-reason to document an exception)', `${first.top.toFixed(0)}..${first.bottom.toFixed(0)}`, `${br.top.toFixed(0)}..${br.bottom.toFixed(0)}`);
        }
      }
    }
  }

  // ---- rows, tables, controls --------------------------------------------------------------
  for (const r of q(arg.sel.listRow)) {
    const h = r.getBoundingClientRect().height;
    if (!near(h, 48, 1)) add('row-height', r, 'list row height', '48px', h.toFixed(1) + 'px');
  }
  for (const r of q(arg.sel.denseRow)) {
    const h = r.getBoundingClientRect().height;
    if (!near(h, 40, 1)) add('row-height', r, 'dense list row height', '40px', h.toFixed(1) + 'px');
  }
  for (const t of q(arg.sel.table)) {
    const dense = t.matches(arg.sel.denseTable) || !!t.closest(arg.sel.denseTable);
    for (const cell of Array.from(t.querySelectorAll('th, td')).filter((x) => visible(x) && !notAudited(x))) {
      const c = cs(cell);
      const isTh = cell.tagName === 'TH';
      const vert = dense && !isTh ? 4 : 8;
      const [pt, pr, pb, pl] = ['padding-top', 'padding-right', 'padding-bottom', 'padding-left'].map((p) => num(c.getPropertyValue(p)));
      if (!near(pt, vert) || !near(pb, vert) || !near(pr, 16) || !near(pl, 16)) {
        add('table-cell', cell, 'table cell padding', `${vert}px 16px`, `${pt}/${pr}/${pb}/${pl}px`);
      }
      if (!isTh) {
        const h = cell.getBoundingClientRect().height;
        const want = dense ? 40 : 48;
        if (!near(h, want, 1) && h < want) add('table-cell', cell, 'table row height', `${want}px`, h.toFixed(1) + 'px');
      }
    }
  }
  for (const b of q(arg.sel.button)) {
    const h = b.getBoundingClientRect().height;
    const want = b.matches(arg.sel.smallButton) ? 28 : b.matches(arg.sel.wideButton) ? 36 : 32;
    if (!near(h, want)) add('button-height', b, 'button height', want + 'px', h.toFixed(1) + 'px');
  }
  for (const t of q(arg.sel.tab)) {
    const h = t.getBoundingClientRect().height;
    if (!near(h, 40)) add('tab-height', t, 'tab height', '40px', h.toFixed(1) + 'px');
  }
  for (const s of q(arg.sel.segment)) {
    const h = s.getBoundingClientRect().height;
    if (!near(h, 28)) add('segment-height', s, 'segmented control item height', '28px', h.toFixed(1) + 'px');
  }

  // ---- clipped text ------------------------------------------------------------------------
  for (const el of all) {
    if (isSvgInner(el)) continue;
    const c = cs(el);
    const clipX = c.overflowX === 'hidden' || c.overflowX === 'clip';
    const clipY = c.overflowY === 'hidden' || c.overflowY === 'clip';
    if (!clipX && !clipY) continue;
    if (el.matches(arg.sel.page) || el === document.body || el === document.documentElement) continue;
    const text = ((el as HTMLElement).innerText || '').trim();
    if (!text) continue;
    if (clipX && el.scrollWidth > el.clientWidth + 1 && c.textOverflow !== 'ellipsis') {
      add('text-clipped', el, 'text is cut off horizontally without an ellipsis', undefined, `${el.scrollWidth - el.clientWidth}px hidden`);
    }
    if (clipY && el.scrollHeight > el.clientHeight + 1) {
      const clamp = c.getPropertyValue('-webkit-line-clamp');
      if (!clamp || clamp === 'none') add('text-clipped', el, 'text is cut off vertically without an ellipsis', undefined, `${el.scrollHeight - el.clientHeight}px hidden`);
    }
  }

  // ---- inline style attributes in the DOM --------------------------------------------------
  const okInline = arg.allowedInline;
  const inlineOk = (prop: string): boolean => okInline.some((a) => (a.endsWith('*') ? prop.startsWith(a.slice(0, -1)) : a === prop));
  for (const el of Array.from(root.querySelectorAll('[style]'))) {
    const st = (el as HTMLElement).style;
    const bad: string[] = [];
    for (let i = 0; i < st.length; i++) if (!inlineOk(st[i])) bad.push(st[i]);
    if (bad.length) add('inline-style', el, 'inline style sets properties that belong in a stylesheet', 'none', bad.join(', '));
  }

  // ---- colours, radius, font sizes: token palette ------------------------------------------
  const probe = document.createElement('span');
  probe.style.display = 'none';
  document.body.appendChild(probe);
  const toRgb = (v: string): string | null => {
    probe.style.color = '';
    probe.style.color = v.trim();
    if (!probe.style.color) return null;
    const m = /rgba?\(\s*(\d+)[ ,]+(\d+)[ ,]+(\d+)/.exec(getComputedStyle(probe).color);
    return m ? `${m[1]},${m[2]},${m[3]}` : null;
  };
  const palette = new Set<string>();
  const radii = new Set<number>();
  const fontSizes = new Set<number>();
  for (const sheet of Array.from(document.styleSheets)) {
    let rules: CSSRuleList;
    try {
      rules = sheet.cssRules;
    } catch {
      continue;
    }
    const walk = (list: CSSRuleList): void => {
      for (const rule of Array.from(list)) {
        if ('cssRules' in rule && !(rule instanceof CSSStyleRule)) walk((rule as CSSGroupingRule).cssRules);
        if (!(rule instanceof CSSStyleRule)) continue;
        if (!/(^|[\s,])(:root|html)\b/.test(rule.selectorText)) continue;
        for (let i = 0; i < rule.style.length; i++) {
          const name = rule.style[i];
          if (!name.startsWith('--')) continue;
          const val = rule.style.getPropertyValue(name).trim();
          if (/^--(r|radius)(-|\d|$)/.test(name)) {
            const n = parseFloat(val);
            if (!Number.isNaN(n)) radii.add(n);
          } else if (/^--(fs|font-size|text)(-|\d|$)/.test(name)) {
            const n = parseFloat(val);
            if (!Number.isNaN(n)) fontSizes.add(n);
          } else {
            const rgb = toRgb(val);
            if (rgb) palette.add(rgb);
          }
        }
      }
    };
    walk(rules);
  }
  for (const c of arg.extraColors) {
    const rgb = toRgb(c);
    if (rgb) palette.add(rgb);
  }
  probe.remove();

  const parseColour = (v: string): { rgb: string; a: number } | null => {
    const m = /rgba?\(\s*(\d+)[ ,]+(\d+)[ ,]+(\d+)(?:[ ,/]+([\d.]+%?))?/.exec(v);
    if (!m) return null;
    let a = 1;
    if (m[4] !== undefined) a = m[4].endsWith('%') ? parseFloat(m[4]) / 100 : parseFloat(m[4]);
    return { rgb: `${m[1]},${m[2]},${m[3]}`, a };
  };
  if (palette.size === 0) {
    add('colour', 'document', 'no colour tokens found in :root; cannot check the palette');
  } else {
    for (const el of all) {
      const c = cs(el);
      const svgInner = isSvgInner(el);
      const checks: Array<[string, string]> = [];
      if (!svgInner) {
        const owns = Array.from(el.childNodes).some((n) => n.nodeType === Node.TEXT_NODE && (n.textContent || '').trim());
        if (owns) checks.push(['color', c.color]);
        checks.push(['background-color', c.backgroundColor]);
        for (const side of ['top', 'right', 'bottom', 'left']) {
          if (num(c.getPropertyValue(`border-${side}-width`)) > 0 && c.getPropertyValue(`border-${side}-style`) !== 'none') {
            checks.push([`border-${side}-color`, c.getPropertyValue(`border-${side}-color`)]);
          }
        }
        if (c.outlineStyle !== 'none' && num(c.outlineWidth) > 0) checks.push(['outline-color', c.outlineColor]);
      } else {
        if (c.fill && c.fill !== 'none') checks.push(['fill', c.fill]);
        if (c.stroke && c.stroke !== 'none') checks.push(['stroke', c.stroke]);
      }
      for (const [prop, value] of checks) {
        const pc = parseColour(value);
        if (!pc || pc.a === 0) continue;
        if (!palette.has(pc.rgb)) add('colour', el, prop + ' is not a token colour', 'a :root token', value);
      }
      if (radii.size) {
        for (const p of ['border-top-left-radius', 'border-top-right-radius', 'border-bottom-left-radius', 'border-bottom-right-radius']) {
          const v = num(c.getPropertyValue(p));
          if (v && !radii.has(v) && !(v >= 999)) add('radius', el, p + ' is not a token', [...radii].join('|') + 'px', v + 'px');
        }
      }
      if (fontSizes.size && !svgInner) {
        const owns = Array.from(el.childNodes).some((n) => n.nodeType === Node.TEXT_NODE && (n.textContent || '').trim());
        const v = num(c.fontSize);
        if (owns && !fontSizes.has(v)) add('font-size', el, 'font size is not a token', [...fontSizes].join('|') + 'px', v + 'px');
      }
    }
  }

  for (const [rule, n] of Object.entries(counts)) {
    if (n > arg.max) out.push({ rule, selector: '(truncated)', message: `${n - arg.max} more ${rule} violations not listed` });
  }
  return out;
}
