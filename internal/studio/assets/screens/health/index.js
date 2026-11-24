// Health: is the index trustworthy, where is the code risky, and what is no longer used.
// Reads: coverage + blindspots (trust checks), hotspots, deadcode, and the read-only `graph` query box.
// Nothing here writes. The query box only ever sends a statement that starts with SELECT or WITH.
import { scopePrefix } from '../navigation/scope.js';
import { h, mount } from '../../core/h.js';
import { loadCss } from '../../core/css.js';
import { isAbort, ToolNotRegisteredError } from '../../core/api.js';
import { number, plural, pathNodes, fileLine } from '../../core/format.js';
import { icon } from '../../core/icons.js';
import { spansOf } from '../../components/code-block.js';
import {
  Page, PageHead, Card, CardHeader, Button, Chip, Row, Table, Banner, Skeleton, SkeletonLines, NotAvailable, ErrorState,
} from '../../components/index.js';
import { loadInto } from './panel.js';
import {
  parseCoverage, parseBlindspots, parseHotspots, parseDeadcode, parseGraphTable, trustChecks, indexVerdict,
  isReadOnlyQuery, explainQueryError, explainNotRun, highlightSql, BLINDSPOT_CAP,
} from './parse.js';

export const title = 'Health';

const DEFAULT_QUERY = "SELECT name, kind, start_line FROM symbols\nWHERE name LIKE 'Capture%' LIMIT 3;";
const UNUSED_STEP = 10;

/** True unless the capability probe worked and the tool is not in it. A failed probe is "unknown": try the tool. */
function offered(ctx, name) { return !(ctx.caps && ctx.caps.ok) || ctx.hasTool(name); }

/**
 * A call that never rejects: `{ ok, value }` or `{ ok: false, error }`. A tool the server lacks is a 404, typed.
 * fresh: ask the tool again instead of using a remembered answer ("Run checks again").
 */
function settle(ctx, name, args, fresh = false) {
  if (!offered(ctx, name)) return Promise.resolve({ ok: false, error: new ToolNotRegisteredError('This tool is not registered on this server.', { tool: name, args, status: 404 }) });
  // strict: a tool that answers with its own error flag is a failure, never an empty list
  return ctx.ask(name, args, { strict: true, fresh }).then((a) => ({ ok: true, value: a }), (e) => ({ ok: false, error: e }));
}

/** File links go to the graph focused on that path. */
const fileHref = (ctx, path) => ctx.href('/graph', { focus: path });

export default async function health(ctx) {
  await loadCss(new URL('./health.css', import.meta.url));

  // ---- KPI cards ---------------------------------------------------------------------------------
  function Kpi(label) {
    const value = h('span', { class: 'med' }, Skeleton({ width: '96px', height: '24px' }));
    const sub = h('span', { class: 'sub sm' }, Skeleton({ width: '140px' }));
    const el = h('div', { class: 'card kpi' }, h('span', { class: 'lbl' }, label), value, sub);
    return {
      el,
      reset() { value.className = 'med'; mount(value, Skeleton({ width: '96px', height: '24px' })); mount(sub, Skeleton({ width: '140px' })); },
      set(v, s, tone) { value.className = 'med' + (tone ? ' hl-' + tone : ''); mount(value, v); mount(sub, s); },
      na(s) { value.className = 'med'; mount(value, '–'); mount(sub, s); },
    };
  }
  const kIndex = Kpi('Index');
  const kBlind = Kpi('Blind spots');
  const kUnused = Kpi('Possibly unused');
  const kHot = Kpi('Hot files');
  const unavailable = (r) => (r.error instanceof ToolNotRegisteredError ? 'Not available on this server' : 'Could not be read');

  // ---- panel slots -------------------------------------------------------------------------------
  const doctorBody = h('div', { class: 'hl-scroll' });
  const hotBody = h('div', { class: 'hl-scroll' });
  const blindBody = h('div', { class: 'hl-scroll' });
  const unusedBody = h('div', { class: 'c' });

  const hotSub = h('span', { class: 'sub sm' }, 'Changed often, and large');
  const doctor = Card({ column: true, label: 'Can you trust the index', class: 'hl-card' }, CardHeader({ title: 'Doctor: can you trust the index?' }), doctorBody);
  const hot = Card({ column: true, label: 'Hot files', class: 'hl-card' }, h('div', { class: 'card-h' }, h('h2', { class: 'h2' }, 'Hot files'), hotSub), hotBody);
  const blind = Card({ column: true, label: 'Blind spots', class: 'hl-card' }, h('div', { class: 'card-h' }, h('h2', { class: 'h2' }, 'Blind spots'), h('span', { class: 'sub sm' }, 'Where answers may be incomplete')), blindBody);
  const query = QueryCard(ctx);
  const unused = Card({ column: true, label: 'Possibly unused code', class: 'hl-unused' }, unusedBody);

  const headLink = Button({ label: 'Run checks again', href: ctx.href('/health'), onClick: (e) => { e.preventDefault(); refresh(true); } });
  const el = Page({ class: 'hl-page' },
    PageHead({ title: 'Health', sub: 'Is the index trustworthy, where is the code risky, and what is no longer used.', actions: headLink }),
    h('div', { class: 'grid cols-4' }, kIndex.el, kBlind.el, kUnused.el, kHot.el),
    h('div', { class: 'hl-grid' }, doctor, hot, blind, query.el),
    unused);

  // ---- data --------------------------------------------------------------------------------------
  let unusedLimit = UNUSED_STEP;
  let blindRows = null;
  let wantKind = ctx.query && ctx.query.kind ? String(ctx.query.kind) : null;
  let run = 0;
  let unusedRun = 0;
  // the chosen folder scope: hot files and unused code answer for it (their tools take a path prefix); the rest cannot
  const inScope = () => (scopePrefix(ctx) ? { path: scopePrefix(ctx) } : {});

  // Each panel fills on its own as its answer arrives; the slowest never holds up the others.
  function refresh(fresh = false) {
    const mine = ++run;
    [kIndex, kBlind, kHot].forEach((k) => k.reset());
    mount(doctorBody, SkeletonLines({ widths: ['80%', '70%', '60%'] }));
    mount(hotBody, SkeletonLines({ widths: ['90%', '85%', '80%', '75%'] }));
    mount(blindBody, SkeletonLines({ widths: ['80%', '70%', '60%'] }));
    const cov = settle(ctx, 'coverage', {}, fresh);
    const bls = settle(ctx, 'blindspots', {}, fresh);
    const hts = settle(ctx, 'hotspots', { limit: 10, ...inScope() }, fresh);
    loadUnused(fresh);
    const live = () => mine === run;

    Promise.all([cov, bls]).then(([c, b]) => {
      if (!live()) return;
      const covData = c.ok ? parseCoverage(c.value) : null;
      const blindData = b.ok ? parseBlindspots(b.value) : null;
      renderDoctor(c, b, covData, blindData);
      renderBlind(b, blindData);
      const checks = trustChecks(covData, blindData);
      const v = indexVerdict(checks);
      if (v) kIndex.set(v.word, v.passing + ' of ' + v.total + ' checks pass', v.ok ? 'ok' : 'warn');
      else kIndex.na(c.ok ? 'No check could run' : unavailable(c));
      if (blindData) kBlind.set((blindData.atLeast || blindData.truncated ? 'At least ' : '') + number(blindData.total), 'Places we can’t see into', blindData.total ? 'warn' : '');
      else kBlind.na(unavailable(b));
    });
    hts.then((r) => { if (live()) renderHot(r); });
  }

  /**
   * The unused-code list alone: "Show 10 more" asks deadcode for the longer page and nothing else, and keeps focus in
   * the list (on the first row it added) instead of dropping it to the page.
   * @param {boolean} [fresh] @param {number} [focusRow] index of the row to focus once the list is drawn
   */
  function loadUnused(fresh = false, focusRow = -1) {
    const mine = ++unusedRun;
    if (focusRow < 0) {
      kUnused.reset();
      mount(unusedBody, h('div', { class: 'pad' }, SkeletonLines({ widths: ['70%', '60%'] })));
    }
    settle(ctx, 'deadcode', { min_certainty: 'possible', limit: unusedLimit, ...inScope() }, fresh).then((r) => {
      if (mine !== unusedRun) return;
      renderUnused(r);
      if (focusRow >= 0) {
        const rows = unusedBody.querySelectorAll('tbody tr');
        const target = rows[Math.min(focusRow, rows.length - 1)];
        const link = target && target.querySelector('a');
        if (link) link.focus();
        ctx.announce('Showing ' + number(rows.length) + ' possibly unused definitions.');
      }
    });
  }

  function renderDoctor(c, b, cov, blindData) {
    if (!c.ok && !b.ok) {
      const e = c.error;
      mount(doctorBody, e instanceof ToolNotRegisteredError
        ? h('div', { class: 'pad' }, NotAvailable({ enabledBy: 'Turns on when the server registers the coverage tool.' }))
        : h('div', { class: 'pad' }, ErrorState({ error: e, onRetry: refresh })));
      return;
    }
    const checks = trustChecks(cov, blindData);
    mount(doctorBody,
      checks.map((k) => h('div', { class: 'row-i tight', title: k.title || null },
        h('span', { class: 'dot ' + k.tone, aria: { hidden: true } }),
        h('span', { class: 'f1' }, k.label, h('span', { class: 'sr-only' }, k.tone === 'ok' ? ': passes' : ': needs a look')),
        k.kind
          ? h('a', { class: 'lnk sm', href: ctx.href('/health', { kind: k.kind }), on: { click: (e) => { e.preventDefault(); openKind(k.kind, true); } } }, k.detail)
          : h('span', { class: 'sub sm' }, k.detail))),
      h('p', { class: 'sub sm hl-foot' }, 'Compiler tools, live updates and database health are not shown: the server has no doctor tool yet.'));
  }

  function renderBlind(b, data) {
    if (!b.ok) {
      mount(blindBody, h('div', { class: 'pad' }, b.error instanceof ToolNotRegisteredError
        ? NotAvailable({ enabledBy: 'Turns on when the server registers the blindspots tool.' })
        : ErrorState({ error: b.error, onRetry: refresh })));
      return;
    }
    if (!data.groups.length) {
      mount(blindBody, h('div', { class: 'pad' }, h('p', { class: 'sub' }, 'The index reports no blind spots.')));
      return;
    }
    const groups = data.groups.map((g) => BlindGroup(ctx, g));
    blindRows = new Map(data.groups.map((g, i) => [g.kind, groups[i]]));
    mount(blindBody, groups,
      data.atLeast ? h('p', { class: 'sub sm hl-foot' }, 'A category stops at ' + BLINDSPOT_CAP + ' findings, so its count is a lower bound.') : null);
    if (wantKind) openKind(wantKind, false);
  }

  /** #/health?kind=<category> (Overview's "See them", the Doctor's "See blind spots"): open that category and show it. */
  function openKind(kind, focus) {
    wantKind = kind;
    const g = blindRows && blindRows.get(kind);
    if (!g) return;
    wantKind = null;
    const btn = g.querySelector('[aria-expanded]');
    if (btn && btn.getAttribute('aria-expanded') !== 'true') btn.click();
    g.scrollIntoView({ block: 'nearest' });
    if (focus && btn) btn.focus();
  }

  function renderHot(r) {
    if (!r.ok) {
      mount(hotBody, h('div', { class: 'pad' }, r.error instanceof ToolNotRegisteredError
        ? NotAvailable({ enabledBy: 'Turns on when the server registers the hotspots tool and the project is a git repository.' })
        : ErrorState({ error: r.error, onRetry: refresh })));
      kHot.na(unavailable(r));
      return;
    }
    const data = parseHotspots(r.value);
    kHot.set(number(data.files.length), 'Ranked by changes and size', '');
    if (!data.files.length) {
      mount(hotBody, h('div', { class: 'pad' }, h('p', { class: 'sub' }, 'No file in the recent history has changed enough to rank. A project without git history has none.')));
      return;
    }
    mount(hotBody,
      Table({
        caption: 'Hot files', dense: true, rowKey: (f) => f.path, class: 'hl-hot',
        columns: [
          { key: 'file', label: 'File', mono: true, render: (f) => h('a', { class: 'lnk hl-link', href: fileHref(ctx, f.path), title: f.why }, ...pathNodes(f.path)) },
          { key: 'commits', label: 'Changes', render: (f) => h('span', { class: 'tnum' }, f.commits === null ? '–' : number(f.commits)) },
          { key: 'with', label: 'Usually changes with', mono: true, render: (f) => (f.partners.length
            // every file the tool names, each a link like the hot file itself
            ? h('span', { class: 'ink2 hl-with' }, f.partners.map((p) => h('a', { class: 'lnk hl-link', href: fileHref(ctx, p.path), aria: { label: p.path + ', changes with ' + f.path + (p.together === null ? '' : ', ' + plural(p.together, 'commit') + ' together') } }, ...pathNodes(p.path))))
            : h('span', { class: 'mut', title: 'No file was committed with this one often enough to list.' }, '–')) },
        ],
        rows: data.files,
      }),
      h('p', { class: 'sub sm hl-foot' }, 'Top ' + data.files.length + ', ranked by change frequency and size' + (data.summary.includes(' x size, ') ? ', ' + data.summary.split(' x size, ')[1] : '.')));
  }

  function renderUnused(r) {
    const head = (extra) => CardHeader({ title: 'Possibly unused code', sub: extra });
    if (!r.ok) {
      mount(unusedBody, head('Definitions nothing calls'), h('div', { class: 'pad' }, r.error instanceof ToolNotRegisteredError
        ? NotAvailable({ enabledBy: 'Turns on when the server registers the deadcode tool.' })
        : ErrorState({ error: r.error, onRetry: refresh })));
      kUnused.na(unavailable(r));
      return;
    }
    const d = parseDeadcode(r.value);
    const total = d.total === null ? d.items.length : d.total;
    kUnused.set(number(total), d.likely ? plural(d.likely, 'likely unused definition') + ', ' + number(d.possible || 0) + ' possible' : 'Definitions nothing calls', '');
    if (!d.items.length) {
      mount(unusedBody, head('Definitions nothing calls'), h('div', { class: 'pad' }, h('p', { class: 'sub' }, 'Every definition the index tracks has a caller, or is a test, an entry point or an export.')));
      return;
    }
    const more = d.items.length < total && unusedLimit < 100;
    mount(unusedBody,
      head('Showing ' + number(d.items.length) + ' of ' + number(total)),
      Table({
        caption: 'Possibly unused code', rowKey: (i) => i.path + ':' + i.line + ':' + i.name,
        columns: [
          { key: 'name', label: 'Definition', render: (i) => h('a', { class: 'lnk mono', href: ctx.href(['symbol', i.name], i.path ? { path: i.path } : undefined) }, i.name) },
          { key: 'kind', label: 'Kind', render: (i) => Chip({ label: i.kind || 'definition' }) },
          { key: 'where', label: 'Where', mono: true, render: (i) => h('a', { class: 'lnk hl-link', href: fileHref(ctx, i.path) }, ...pathNodes(fileLine(i.path, i.line))) },
          { key: 'grade', label: 'How sure', render: (i) => Chip({ label: i.grade === 'likely' ? 'Likely unused' : 'Possibly unused', tone: i.grade === 'likely' ? 'warn' : 'default' }) },
          { key: 'why', label: 'Why it is listed', render: (i) => h('span', { class: 'sub sm' }, i.why.replace(/^(likely|possibly) unused, \d+ line\(s\): /i, '')) },
        ],
        rows: d.items,
      }),
      h('div', { class: 'r ac jb hl-foot-row' },
        h('p', { class: 'sub sm' }, d.notes[0] || ''),
        more ? Button({
          label: 'Show ' + UNUSED_STEP + ' more', size: 'sm',
          onClick: (e) => {
            const btn = e && e.currentTarget;
            if (btn) { btn.disabled = true; btn.setAttribute('aria-busy', 'true'); }
            const first = d.items.length;
            unusedLimit += UNUSED_STEP;
            loadUnused(false, first);
          },
        }) : null));
  }

  refresh();
  return {
    el,
    // Same screen, new query (a "See them" link to a category): open it without asking anything again.
    update(c) { if (c.query && c.query.kind) openKind(String(c.query.kind), true); },
    destroy() { run += 1; unusedRun += 1; },
  };
}

/** Findings asked per page when a category is opened. */
const FINDINGS_STEP = 10;

/**
 * One blind-spot category: a row that opens to its findings. The whole answer lists only the first findings it has room
 * for, so a category it cut short (or left out) is asked for on its own (`blindspots` with `kind`), a page at a time.
 */
function BlindGroup(ctx, g) {
  let open = false;
  let asked = false;
  const list = h('div', { class: 'hl-findings', hidden: true });
  const count = (g.atLeast ? 'At least ' : '') + plural(g.count, g.unit);
  const row = Row({
    title: g.title,
    sub: g.examples.length ? fileLine(g.examples[0].path, g.examples[0].line) + (g.examples[0].name ? ' · ' + g.examples[0].name : '') : undefined,
    icon: 'alert', iconTone: g.tone, mono: false,
    trailing: [Chip({ label: count, tone: g.tone === 'warn' ? 'warn' : 'default' }), icon('chevronDown', { size: 's' })],
    onClick: () => {
      open = !open;
      row.setAttribute('aria-expanded', String(open));
      list.hidden = !open;
      row.classList.toggle('on', open);
      if (open && !asked && needsAsking()) { asked = true; more(0); }
    },
  });
  row.setAttribute('aria-expanded', 'false');

  let shown = g.examples.slice(0, FINDINGS_STEP);
  let total = g.count;
  const needsAsking = () => shown.length < Math.min(g.count, FINDINGS_STEP) && offered(ctx, 'blindspots');

  const finding = (e) => h('a', { class: 'hl-finding', href: ctx.href('/graph', { focus: e.path }), title: e.why },
    h('span', { class: 'mono ell' }, fileLine(e.path, e.line)), h('span', { class: 'sub sm ell' }, e.name));

  function draw(extra) {
    const left = total - shown.length;
    mount(list,
      shown.map(finding),
      extra || null,
      h('div', { class: 'r ac jb hl-foot-row' },
        h('p', { class: 'sub sm hl-foot' }, 'Showing ' + number(shown.length) + ' of ' + (g.atLeast ? 'at least ' : '') + number(total) + '.'),
        left > 0 && asked && offered(ctx, 'blindspots')
          ? Button({ label: 'Show ' + Math.min(FINDINGS_STEP, left) + ' more', size: 'sm', onClick: () => more(shown.length, true) })
          : null));
  }

  async function more(offset, focusNew = false) {
    if (offset === 0) mount(list, h('div', { class: 'pad' }, SkeletonLines({ widths: ['70%', '60%'] })));
    try {
      const a = await ctx.ask('blindspots', { kind: g.kind, limit: FINDINGS_STEP, offset }, { strict: true });
      const page = parseBlindspots(a);
      const got = (page.groups.find((x) => x.kind === g.kind) || { examples: [] }).examples;
      const pageTotal = a.result && a.result.page && typeof a.result.page.total === 'number' ? a.result.page.total : null;
      shown = offset === 0 ? got : shown.concat(got);
      if (pageTotal !== null) total = Math.max(pageTotal, shown.length);
      draw();
      if (focusNew) { const links = list.querySelectorAll('a.hl-finding'); if (links[offset]) links[offset].focus(); }
    } catch (err) {
      if (isAbort(err)) return;
      // What the whole answer listed stays; the failure is said under it.
      draw(err instanceof ToolNotRegisteredError ? null : h('div', { class: 'pad' }, ErrorState({ error: err, onRetry: () => more(offset, focusNew) })));
    }
  }

  draw();
  return h('div', { class: 'hl-group' }, row, list);
}

/** "Ask the index directly": a read-only SQL box over the `graph` tool. */
function QueryCard(ctx) {
  const area = h('textarea', {
    class: 'hl-sql', rows: 2, spellcheck: false, autocomplete: 'off', aria: { label: 'SQL query, read only' }, value: DEFAULT_QUERY,
  });
  // The text box is transparent over a highlighted copy of its text (keywords, strings, comments).
  const shadow = h('pre', { class: 'hl-sql hl-sql-hi', aria: { hidden: true } });
  const paint = () => { mount(shadow, ...spansOf(highlightSql(area.value)), '\n'); shadow.scrollTop = area.scrollTop; };
  area.addEventListener('input', paint);
  area.addEventListener('scroll', () => { shadow.scrollTop = area.scrollTop; });
  paint();
  const editor = h('div', { class: 'hl-editor' }, shadow, area);
  const status = h('span', { class: 'sub sm', role: 'status', aria: { live: 'polite' } }, 'Only SELECT and WITH run here.');
  const out = h('div', { class: 'hl-out' });
  const runBtn = Button({ label: 'Run', variant: 'primary', size: 'sm', onClick: () => runQuery() });
  area.addEventListener('keydown', (e) => { if (e.key === 'Enter' && (e.metaKey || e.ctrlKey)) { e.preventDefault(); runQuery(); } });
  let seq = 0;

  function showError(ex) {
    mount(out, Banner({ tone: 'crit', live: true, title: ex.title + ' ' }, ex.text), ex.raw && ex.raw !== ex.text ? h('p', { class: 'sub sm mono hl-raw' }, ex.raw) : null);
  }

  async function runQuery() {
    const sql = area.value;
    const mine = ++seq;
    if (!isReadOnlyQuery(sql)) {
      // Never sent: the box only runs SELECT or WITH.
      status.textContent = 'Not run';
      showError(explainNotRun(sql));
      return;
    }
    if (!(ctx.caps && ctx.caps.ok ? ctx.hasTool('graph') : true)) {
      mount(out, NotAvailable({ enabledBy: 'Turns on when the server registers the graph tool.' }));
      return;
    }
    runBtn.disabled = true;
    status.textContent = 'Running…';
    const t0 = performance.now();
    try {
      const a = await ctx.ask('graph', { query: sql, limit: 50 });
      if (mine !== seq) return;
      const ms = Math.max(1, Math.round(performance.now() - t0));
      if (a.is_error) {
        status.textContent = 'Not run';
        showError(explainQueryError(a.text));
        return;
      }
      const t = parseGraphTable(a.text);
      const shown = t.rows.length;
      status.textContent = plural(shown, 'row') + ' · ' + ms + ' ms';
      if (!t.columns.length) { mount(out, h('p', { class: 'sub' }, 'The query ran and returned nothing to show.')); return; }
      const capped = (a.result && a.result.truncated) || (t.capped !== null && shown >= Math.min(t.capped, 200));
      mount(out,
        t.rows.length
          ? h('div', { class: 'hl-result', role: 'region', tabindex: 0, aria: { label: 'Query result' } },
            Table({
              caption: 'Query result', dense: true,
              columns: t.columns.map((c, i) => ({ key: 'c' + i, label: c, mono: true, render: (r) => r[i] === undefined ? '' : r[i] })),
              rows: t.rows,
            }))
          : h('p', { class: 'sub' }, 'No rows matched.'),
        capped ? h('p', { class: 'sub sm' }, 'Showing the first ' + number(shown) + ' rows. Add a tighter WHERE or LIMIT to see others.') : null,
        t.ambiguous ? h('p', { class: 'sub sm' }, plural(t.ambiguous, 'row') + ' held a " | " inside a value, so its cells may be shifted.') : null);
    } catch (err) {
      if (isAbort(err)) return;
      status.textContent = 'Not run';
      mount(out, err instanceof ToolNotRegisteredError
        ? NotAvailable({ enabledBy: 'Turns on when the server registers the graph tool.' })
        : ErrorState({ error: err, onRetry: runQuery }));
    } finally {
      runBtn.disabled = false;
    }
  }

  const el = Card({ column: true, label: 'Ask the index directly', class: 'hl-card' },
    h('div', { class: 'card-h' }, h('h2', { class: 'h2' }, 'Ask the index directly'), h('span', { class: 'sub sm' }, 'Read-only')),
    h('div', { class: 'pad c g12 f1 hl-qbody' },
      editor,
      h('div', { class: 'r ac jb' }, status, runBtn),
      out));
  return { el };
}
