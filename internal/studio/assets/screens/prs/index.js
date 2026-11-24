// Pull request review and compare. Route: #/prs/<base>..<head>[?tab=compare]. There is no pull request list on this server,
// so a "pull request" is a range of commits. Data: `changes` (what the range touches, what depends on it, the tests), each
// list asked for on its own (kind=…) and paged, so a long list never hides the others; and `owners`.
import { h, mount } from '../../core/h.js';
import { loadCss } from '../../core/css.js';
import { isAbort, ApiError, ToolNotRegisteredError } from '../../core/api.js';
import { number, plural } from '../../core/format.js';
import {
  Page, Card, Row, Button, Chip, ConfidenceBadge, Avatar, Banner, Input, EmptyState, NotAvailable, ErrorState, SkeletonLines, toast,
} from '../../components/index.js';
import {
  parseChanges, parseOwners, parseRange, rangeOf, riskTone, pickForOwners, mergeOwners, buildComment, shortLimit, reviewerLine, toolMessage,
  riskWord, plainRangeError, parseChangesPage,
} from './parse.js';
import { dataOf } from '../../core/api.js';
import { parsePolicy, parseArch, buildRules, toSarif } from '../rules/parse.js';
import { downloadText } from '../../core/download.js';

export const title = 'Pull requests';

const OWNER_SAMPLE = 3;
const PAGE = 25;
const OTHER_LISTS = ['file', 'reached', 'test'];

function chevron() {
  return h('span', { class: 'pr-chev', aria: { hidden: true } }, h('svg', { class: 'ic', viewBox: '0 0 24 24', aria: { hidden: true } }, h('path', { d: 'm9 6 6 6-6 6' })));
}

/** @param {ScreenContext} ctx0 */
export default async function prs(ctx0) {
  await loadCss(new URL('./prs.css', import.meta.url));
  let ctx = ctx0;
  const range = String((ctx.params && ctx.params.id) || '');
  const { base, head } = parseRange(range);
  const st = { token: 0, data: null, reviewers: null, reviewersState: 'idle', lists: {} };
  const tab = () => (String((ctx.query || {}).tab || '') === 'compare' ? 'compare' : 'pr');

  // ---- heading and tabs -------------------------------------------------------------------------
  const tabBtn = (id, label) => h('button', {
    type: 'button', role: 'tab', id: 'pr-tab-' + id, class: tab() === id ? 'on' : '', aria: { selected: tab() === id, controls: 'pr-panel' }, tabindex: tab() === id ? 0 : -1,
    on: { click: () => ctx.setQuery({ tab: id === 'compare' ? 'compare' : null }) },
  }, label);
  const tabs = h('div', { class: 'seg', role: 'tablist', aria: { label: 'View' } }, tabBtn('pr', 'This pull request'), tabBtn('compare', 'Compare two snapshots'));
  tabs.addEventListener('keydown', (e) => {
    if (e.key !== 'ArrowRight' && e.key !== 'ArrowLeft') return;
    const btns = [...tabs.children];
    const i = btns.indexOf(document.activeElement);
    if (i < 0) return;
    e.preventDefault();
    const next = btns[(i + (e.key === 'ArrowRight' ? 1 : btns.length - 1)) % btns.length];
    next.focus();
    next.click();
  });
  function paintTabs() {
    [...tabs.children].forEach((b) => {
      const on = b.id === 'pr-tab-' + (tab() === 'compare' ? 'compare' : 'pr');
      b.classList.toggle('on', on);
      b.setAttribute('aria-selected', String(on));
      b.setAttribute('tabindex', on ? '0' : '-1');
    });
  }

  const heading = range
    ? h('div', { class: 'c g6' },
      h('div', { class: 'r ac g8' }, Chip({ label: 'Range', tone: 'line' }), h('span', { class: 'mono mut' }, base + ' → ' + head)),
      h('h1', { class: 'h1' }, 'Review of ' + range))
    : h('div', { class: 'c g4' }, h('h1', { class: 'h1' }, 'Pull request review'), h('p', { class: 'sub' }, 'See what a change puts at risk before it merges.'));
  const panel = h('div', { class: 'c g16 fill pr-panel', role: 'tabpanel', id: 'pr-panel', aria: { labelledby: 'pr-tab-pr' } });
  const el = Page({ class: 'pr-page' }, h('div', { class: 'r jb ae' }, heading, tabs), panel);

  // ---- the tabs -------------------------------------------------------------------------------
  function paintPanel() {
    paintTabs();
    if (range) ctx.setTrail([{ label: 'Overview' }, { label: 'Pull requests' }, { label: range }]);
    panel.setAttribute('aria-labelledby', 'pr-tab-' + (tab() === 'compare' ? 'compare' : 'pr'));
    if (tab() === 'compare') {
      mount(panel, Card({ pad: true, label: 'Compare two snapshots' },
        NotAvailable({ feature: 'Compare two snapshots', enabledBy: 'Turns on when the server keeps snapshots of the code’s structure to compare.' })));
      return;
    }
    if (!range) { renderForm(); return; }
    if (st.data) renderPr(); else load();
  }

  function renderForm() {
    const baseIn = Input({ label: 'Base', value: '', placeholder: 'For example main', class: 'mono pr-in', onEnter: go });
    const headIn = Input({ label: 'Head', value: 'HEAD', placeholder: 'HEAD', class: 'mono pr-in', onEnter: go });
    const msg = h('span', { class: 'crit-ink sm', role: 'alert' });
    function go() {
      const b = baseIn.input.value.trim();
      if (!b) { msg.textContent = 'Type the branch, tag or commit the change starts from.'; baseIn.input.focus(); return; }
      ctx.navigate('/prs/' + encodeURIComponent(rangeOf(b, headIn.input.value)));
    }
    mount(panel,
      Card({ pad: true, label: 'Choose a range', class: 'r ac g16 w' },
        h('span', { class: 'ink2' }, 'Review'), baseIn, h('span', { class: 'ink2' }, 'to'), headIn,
        Button({ label: 'Review changes', variant: 'primary', onClick: go }), msg),
      Card({ pad: true }, EmptyState({ icon: 'pullRequest', title: 'Review a range of commits', text: 'This server has no pull request list yet, so a review starts from two points in git history, such as main and your branch. Nothing is sent anywhere.' })));
  }

  // ---- loading --------------------------------------------------------------------------------
  async function load() {
    const token = ++st.token;
    st.data = null; st.reviewers = null; st.reviewersState = 'idle';
    if (!ctx.hasTool('changes')) { mount(panel, Card({ pad: true }, NotAvailable({ feature: 'Pull request review', enabledBy: 'Turns on when the server registers the changes tool.' }))); return; }
    const slow = setTimeout(() => { if (token === st.token) mount(panel, Card({ pad: true }, SkeletonLines({ widths: ['30%', '85%', '60%', '75%'], label: 'Reading the range' }))); }, 150);
    try {
      // the changed symbols first: the summary (counts, risk) comes with them
      const args = { base, head, kind: 'changed', limit: PAGE };
      const answer = await ctx.ask('changes', args);
      clearTimeout(slow);
      if (token !== st.token) return;
      if (answer.is_error) throw new ApiError(toolMessage(answer.text), { tool: 'changes', args });
      st.data = parseChanges(answer);
      st.lists = { changed: { rows: st.data.changed, page: st.data.page, state: 'done' } };
      for (const k of OTHER_LISTS) st.lists[k] = { rows: [], page: null, state: 'loading' };
      renderPr();
      if (st.data.status !== 'ok') return;
      loadReviewers(token);
      // the other lists come from the same analysis, which the server keeps for a while, so these are quick
      await Promise.all(OTHER_LISTS.map((k) => loadList(k, token)));
    } catch (err) {
      clearTimeout(slow);
      if (isAbort(err) || token !== st.token) return;
      mount(panel, err instanceof ToolNotRegisteredError ? Card({ pad: true }, NotAvailable({ feature: 'Pull request review', enabledBy: 'Turns on when the server registers the changes tool.' })) : ErrorState({ error: err, onRetry: load }));
    }
  }

  /** One page of one list; the first page replaces the skeleton, later pages are appended. */
  async function loadList(kind, token, offset = 0) {
    const list = st.lists[kind];
    const args = { base, head, kind, limit: PAGE, ...(offset ? { offset } : {}) };
    list.state = offset ? 'more' : 'loading';
    paintList(kind);
    try {
      const answer = await ctx.ask('changes', args);
      if (token !== st.token) return;
      if (answer.is_error) throw new ApiError(toolMessage(answer.text), { tool: 'changes', args });
      const got = parseChangesPage(answer, kind);
      list.rows = offset ? list.rows.concat(got.rows) : got.rows;
      list.page = got.page;
      list.state = 'done';
    } catch (err) {
      if (isAbort(err) || token !== st.token) return;
      list.state = 'failed';
      list.error = err;
    }
    paintList(kind);
    if (offset && list.state === 'done') {
      const host = listHosts[kind];
      const first = host && host.querySelectorAll('a.row-i')[offset];
      if (first) first.focus();
    }
  }

  async function loadReviewers(token) {
    const d = st.data;
    if (!d || d.status !== 'ok') return;
    if (!ctx.hasTool('owners')) { st.reviewersState = 'unavailable'; paintReviewers(); return; }
    st.reviewersState = 'loading'; paintReviewers();
    const picks = pickForOwners(d.changed, OWNER_SAMPLE);
    try {
      const answers = await Promise.all(picks.map((p) => ctx.ask('owners', { symbol: p.qualified, path: p.path, limit: 5 })
        .then((a) => ({ symbol: p.qualified, people: parseOwners(a) }))
        .catch((e) => { if (isAbort(e)) throw e; return { symbol: p.qualified, people: [], error: e }; })));
      if (token !== st.token) return;
      if (answers.length && answers.every((a) => a.error)) {
        st.reviewersState = answers.every((a) => a.error instanceof ToolNotRegisteredError) ? 'unavailable' : 'failed';
      } else {
        st.reviewers = mergeOwners(answers).slice(0, 3);
        st.reviewersState = 'done';
      }
    } catch (err) {
      if (isAbort(err) || token !== st.token) return;
      st.reviewersState = 'failed';
    }
    paintReviewers();
  }

  // ---- the review -----------------------------------------------------------------------------
  let reviewersHost = null;
  let rulesHost = null;
  let sarifBtn = null;

  /** The policy check for this range (policy base..head): the rules it breaks, each a link to the rule. */
  async function loadRules(token) {
    if (!rulesHost) return;
    // as in the mock: one banner, red when a rule fails, each failing rule a link to it
    const head2 = h('h2', { class: 'sr-only' }, 'Rule failures');
    if (!ctx.hasTool('policy')) {
      mount(rulesHost, head2, Card({ pad: true }, NotAvailable({ feature: 'Rule failures', enabledBy: 'Turns on when the server registers the policy tool.' })));
      return;
    }
    mount(rulesHost, head2, Card({ pad: true }, SkeletonLines({ widths: ['80%', '60%'], label: 'Checking the rules' })));
    try {
      // the architecture answer names each boundary rule, so a failure links to the same rule the Rules screen shows
      const [polA, archA] = await Promise.all([
        ctx.ask('policy', { base, head }, { strict: true }).then(dataOf),
        ctx.hasTool('arch') ? ctx.ask('arch', {}, { strict: true }).then(dataOf).catch((e) => { if (isAbort(e)) throw e; return null; }) : null,
      ]);
      if (token !== st.token) return;
      const built = buildRules(parsePolicy(polA), parseArch(archA));
      const failing = built.rules.filter((r) => r.tone !== 'ok' && r.count > 0);
      st.rules = { built, failing };
      const lead = plural(failing.length, 'rule') + (failing.length === 1 ? ' fails.' : ' fail.');
      mount(rulesHost, head2, failing.length
        ? Banner({ tone: 'crit', title: lead + ' ' }, h('span', null, ...failing.flatMap((r, i) => [i ? ' ' : null, h('a', { class: 'pr-rule', href: ctx.href(['rules', r.id]) },
          r.title + ' fails in ' + plural(r.count, 'place') + '. See the rule.')]).filter(Boolean)))
        : Banner({ tone: 'ok', title: 'No rule fails in this range.' }));
      sarifBtn.disabled = !failing.length;
      sarifBtn.title = failing.length ? '' : 'No rule fails, so there is nothing to report.';
    } catch (err) {
      if (isAbort(err) || token !== st.token) return;
      mount(rulesHost, head2, h('p', { class: 'sub sm' }, 'The rule check could not run for this range: ' + (err && err.message ? err.message : 'unknown error') + '.'));
    }
  }

  function downloadSarif() {
    if (!st.rules || !st.rules.failing.length) return;
    downloadText('graphlume-' + range.replace(/[^A-Za-z0-9._-]+/g, '_') + '.sarif', JSON.stringify(toSarif(st.rules.built, { rules: st.rules.failing }), null, 2), 'application/sarif+json');
    ctx.announce('Downloaded the SARIF report');
  }

  const listHosts = {};
  const LIST_META = {
    file: { n: 1, label: 'Changed', noun: 'file' },
    changed: { n: 2, label: 'Functions', noun: 'symbol', extra: 'pr-col-fn' },
    reached: { n: 3, label: 'Depend on them', noun: 'function' },
    test: { n: 4, label: 'Tests', noun: 'test' },
  };

  function column(kind, headline, extraFoot) {
    const m = LIST_META[kind];
    const host = h('div', { class: 'pr-scroll' });
    listHosts[kind] = host;
    const title = m.n + ' · ' + m.label;
    return Card({ column: true, label: m.label, class: 'f1 pr-col' + (m.extra ? ' ' + m.extra : '') },
      h('div', { class: 'card-h pr-col-h' }, h('div', { class: 'c pr-col-head' }, h('h2', { class: 'lbl', title }, title), h('span', { class: 'h3', title: headline }, headline))),
      host, extraFoot || null);
  }

  // links carry the definition's file, so a common name opens that definition and not a list of same-named ones
  function symbolHref(qualified, path) { return ctx.href('/symbol/' + encodeURIComponent(qualified), path ? { path } : {}); }
  function graphRef(qualified, path) { return path ? qualified + '@' + path : qualified; }

  function rowFor(kind, r) {
    if (kind === 'file') {
      const sym = /(\d+) changed symbol/.exec(r.why);
      return Row({
        title: h('span', { class: 'mono', title: r.path }, baseName(r.path)), sub: dirName(r.path), href: ctx.href('/folders', dirName(r.path) === '.' ? {} : { focus: dirName(r.path) }),
        trailing: h('span', { class: 'chip' }, sym ? plural(Number(sym[1]), 'symbol') : 'not indexed'), class: 'pr-file',
      });
    }
    if (kind === 'changed') return Row({ title: h('span', { class: 'mono', title: r.qualified }, r.name), sub: r.config ? 'Setting in ' + baseName(r.path) : baseName(r.path), href: symbolHref(r.qualified, r.path), class: 'pr-sym' });
    if (kind === 'reached') return Row({ title: h('span', { class: 'mono', title: r.qualified }, r.name), sub: r.hops ? plural(r.hops, 'hop') + ' away' : baseName(r.path), href: ctx.href('/graph', { focus: graphRef(r.qualified, r.path) }), trailing: ConfidenceBadge({ grade: r.confidence }), class: 'pr-sym' });
    return Row({ title: h('span', { class: 'mono', title: r.qualified }, r.name), sub: baseName(r.path), href: symbolHref(r.qualified, r.path), class: 'pr-sym' });
  }

  /** A column's rows, its "Showing n of N" line and its next page. */
  function paintList(kind) {
    const host = listHosts[kind];
    const list = st.lists[kind];
    if (!host || !list) return;
    if (list.state === 'loading') { mount(host, h('div', { class: 'pr-pad' }, SkeletonLines({ widths: ['80%', '60%', '70%'], label: 'Reading ' + LIST_META[kind].label.toLowerCase() }))); return; }
    if (list.state === 'failed') {
      mount(host, h('div', { class: 'c g8 pr-pad' }, h('span', { class: 'sub sm' }, 'This list could not be read.'),
        Button({ label: 'Retry', size: 'sm', onClick: () => loadList(kind, st.token) })));
      return;
    }
    const kids = list.rows.length ? list.rows.map((r) => rowFor(kind, r)) : [h('span', { class: 'sub sm pr-pad' }, kind === 'test' ? 'No test reaches the change.' : kind === 'reached' ? 'Nothing else depends on the change.' : 'None listed.')];
    const total = list.page ? list.page.total : list.rows.length;
    const foot = [];
    if (total > list.rows.length || (kind === 'changed' && st.data.symbols > total)) {
      const next = list.page && list.page.nextOffset;
      const left = Math.max(0, total - list.rows.length);
      foot.push(h('div', { class: 'c g8 pr-pad pr-more' },
        h('span', { class: 'sub sm' }, 'Showing ' + number(list.rows.length) + ' of ' + number(total)
          + (kind === 'changed' && st.data.symbols > total ? ' analysed; ' + number(st.data.symbols) + ' changed in all' : '') + '.'),
        next ? Button({ label: list.state === 'more' ? 'Loading…' : 'Show ' + number(Math.min(PAGE, left)) + ' more', size: 'sm', disabled: list.state === 'more', onClick: () => loadList(kind, st.token, next) }) : null));
    }
    mount(host, ...kids, ...foot);
  }

  function renderPr() {
    const d = st.data;
    if (d.status === 'bad_range') {
      // plain words first; the tool, its arguments and its own message sit in the collapsed detail; Retry asks again
      mount(panel, ErrorState({
        title: 'This range could not be read. ',
        text: plainRangeError(d.message) + ' ' + (d.notes[0] || 'Check that both revisions exist in this repository. A remote branch is named origin/<branch>.'),
        error: Object.assign(new Error(d.message), { tool: 'changes', args: { base, head } }),
        tool: 'changes', args: { base, head }, onRetry: load,
      }));
      return;
    }
    if (d.status === 'empty') {
      mount(panel, Card({ pad: true }, EmptyState({ icon: 'pullRequest', title: 'No code changed in ' + range, text: 'The two points are the same, or the commits between them touch no indexed files.' })));
      return;
    }
    const level = riskWord(d);
    const nonTests = Math.max(0, d.reached - d.tests);
    const first = d.changed.slice().sort((a, b) => (b.direct + b.further) - (a.direct + a.further)).find((c) => !c.config);

    const riskCard = Card({ pad: true, label: 'Risk', class: 'r ac g24 pr-risk' },
      h('div', { class: 'c g4 pr-risk-word' }, h('span', { class: 'lbl' }, 'Risk'), h('span', { class: 'big pr-level pr-' + riskTone(d.risk) }, level),
        d.score !== undefined ? h('span', { class: 'sub sm' }, d.score + ' of 100') : null),
      h('div', { class: 'vr' }),
      h('p', { class: 'pr-sentence' }, 'This change touches ', h('b', null, plural(d.symbols, 'symbol')), ' in ', h('b', null, plural(d.files, 'file')), '. It can reach ', h('b', null, number(d.reached)), ' more, ',
        h('b', null, number(d.tests)), (d.tests === 1 ? ' of them a test' : ' of them tests'), '.', d.depth ? ' The analysis stopped at depth ' + d.depth + ', so the real reach may be wider.' : ''),
      h('span', { class: 'sp' }),
      h('div', { class: 'c g4 pr-tests' }, h('span', { class: 'sub sm' }, 'Tests that reach the change'), h('span', { class: 'med tnum' }, number(d.tests))));

    const c1 = column('file', plural(d.files, 'file'));
    const c2 = column('changed', number(d.symbols) + ' changed');
    const c3 = column('reached', plural(nonTests, 'function'),
      first ? h('a', { class: 'lnk sm pr-pad pr-graph', href: ctx.href('/graph', { lens: 'impact', focus: graphRef(first.qualified, first.path) }), title: 'The impact of ' + first.qualified + ', the changed symbol with the most dependents' }, 'See the biggest change on the graph') : null);
    const c4 = column('test', number(d.tests) + ' reach them');

    reviewersHost = h('section', { class: 'card pad c g12 pr-reviewers', 'aria-label': 'Suggested reviewers' });
    rulesHost = h('section', { class: 'c g8 pr-rules', 'aria-label': 'Rule failures' });
    sarifBtn = Button({ label: 'Download SARIF report', wide: true, disabled: true, title: 'Waiting for the rule check.', onClick: downloadSarif });
    const limits = d.limits.length ? Banner({ tone: 'warn', title: 'What we couldn’t see.', class: 'pr-limits' },
      h('span', { class: 'c g4' }, d.limits.map((l) => h('span', { title: l.text }, ' ' + shortLimit(l.text))))) : null;
    const aside = h('aside', { class: 'c g16 pr-aside', 'aria-label': 'Reviewers, rules and limits' },
      reviewersHost,
      rulesHost,
      limits,
      h('section', { class: 'c g8 pr-actions' }, Button({ label: 'Copy as PR comment', variant: 'primary', wide: true, onClick: copyComment }), sarifBtn));
    mount(panel, riskCard, h('div', { class: 'r g16 st fill pr-cols' }, h('div', { class: 'r f1 g8 st pr-pipeline' }, c1, chevron(), c2, chevron(), c3, chevron(), c4), aside));
    for (const k of ['file', 'changed', 'reached', 'test']) paintList(k);
    paintReviewers();
    loadRules(st.token);
  }

  function paintReviewers() {
    if (!reviewersHost) return;
    const kids = [h('h2', { class: 'lbl' }, 'Suggested reviewers')];
    if (st.reviewersState === 'unavailable') kids.push(h('span', { class: 'sub sm' }, 'Not available on this server. Turns on when the server registers the owners tool.'));
    else if (st.reviewersState === 'failed') kids.push(h('span', { class: 'sub sm' }, 'The owners tool did not answer.'));
    else if (st.reviewersState !== 'done') kids.push(SkeletonLines({ widths: ['70%', '50%'], label: 'Finding reviewers' }));
    else if (!st.reviewers.length) kids.push(h('span', { class: 'sub sm' }, 'Git history names nobody who recently changed the code this reaches.'));
    else {
      for (const p of st.reviewers) {
        kids.push(h('div', { class: 'r ac g12 pr-person', title: p.why || undefined }, Avatar({ name: p.name, size: 'lg' }), h('div', { class: 'c f1' }, h('span', { class: 'b' }, p.name), h('span', { class: 'sub sm' }, reviewerLine(p)))));
      }
      kids.push(h('span', { class: 'sub sm' }, 'Who changed this code lately, from git history. Not who must approve.'));
    }
    mount(reviewersHost, ...kids);
  }

  async function copyComment() {
    const lists = st.lists;
    const md = buildComment({ range, changes: { ...st.data, reachedItems: (lists.reached && lists.reached.rows) || [], testItems: (lists.test && lists.test.rows) || [], fileItems: (lists.file && lists.file.rows) || [] }, reviewers: st.reviewers || [] });
    try {
      await navigator.clipboard.writeText(md);
    } catch {
      const ta = h('textarea', { class: 'sr-only', value: md, tabindex: -1, 'aria-hidden': 'true' });
      document.body.appendChild(ta);
      ta.select();
      let ok = false;
      try { ok = document.execCommand('copy'); } catch { ok = false; }
      ta.remove();
      if (!ok) { toast('Could not copy.', { tone: 'warn' }); return; }
    }
    toast('Comment copied. Paste it into the pull request.', { tone: 'ok' });
  }

  paintPanel();

  return {
    el,
    title: range ? 'Review of ' + range : 'Pull requests',
    update(ctx2) {
      ctx = ctx2;
      paintPanel();
    },
    destroy() { st.token++; },
  };
}

function baseName(p) { const i = p.lastIndexOf('/'); return i >= 0 ? p.slice(i + 1) : p; }
function dirName(p) { const i = p.lastIndexOf('/'); return i > 0 ? p.slice(0, i) : '.'; }
