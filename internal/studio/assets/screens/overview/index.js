// Overview (#/): the project at a glance. Every figure is a tool answer: `overview` and `coverage` for the index, `graph`
// (read-only SQL) for the certainty mix, `blindspots`, `busfactor`, `policy` and `vulns` for what needs you, and `structure`
// or `hotspots` for where changes are happening. A source that is not registered is left out or shown as Not available.
import { h, mount } from '../../core/h.js';
import { loadCss } from '../../core/css.js';
import { ToolNotRegisteredError } from '../../core/api.js';
import { number, plural, relativeTime, exactTime, percent } from '../../core/format.js';
import { icon } from '../../core/icons.js';
import { Page, PageHead, Card, CardHeader } from '../../components/card.js';
import { Button } from '../../components/button.js';
import { Banner } from '../../components/banner.js';
import { SkeletonLines } from '../../components/skeleton.js';
import { ErrorState } from '../../components/error-state.js';
import { Chip } from '../../components/chip.js';
import { Row } from '../../components/row.js';
import { EmptyState } from '../../components/empty-state.js';
import { applyOverview, applyPolicy, sharedAnswer } from './shellfacts.js';
import { toolCaller, fill, live, na, box, SQL, loadLanguages } from './kit.js';
import {
  parseOverview, indexState, builtAt, parseConfidenceMix, shareWords,
  parseBlindspots, parseHotspots, parseHotspotsSummary, foldersFromHotspots, parseStructure, rankChangeFolders, parseBusfactor,
  parsePolicy, attentionRows, needsTotals,
} from './parse.js';
import { shortShare } from '../settings/parse.js';
import { scopeOfRoute, scopedHref } from '../navigation/scope.js';

const STATE_CHIP = {
  live: { tone: 'ok', dot: 'ok', label: 'Up to date', title: 'The index was built from the commit that is checked out now.' },
  stale: { tone: 'warn', dot: 'warn', label: 'Out of date', title: 'The repository has moved on since this index was built.' },
  indexing: { tone: 'acc', dot: 'acc', label: 'Indexing', title: 'The index is being built.' },
  unknown: { tone: '', dot: '', label: 'Status unknown', title: 'The server did not say.' },
};

/** Open the search overlay the way a person does: the shell listens for Ctrl or Cmd plus K. */
function openSearch() {
  document.dispatchEvent(new KeyboardEvent('keydown', { key: 'k', ctrlKey: true, bubbles: true }));
}

/** @param {ScreenContext} ctx */
export default async function overview(ctx) {
  await loadCss(new URL('./overview.css', import.meta.url));
  const call = toolCaller(ctx, { shared: { overview: () => sharedAnswer('overview'), policy: () => sharedAnswer('policy') } });
  // the scope chosen in the scope picker, carried in the URL (?scope=); '' is the whole project
  const scope = scopeOfRoute('/', ctx.query);
  const has = (t) => ctx.hasTool(t);
  const settle = (p) => p.then((value) => ({ ok: true, value }), (error) => ({ ok: false, error }));

  const head = PageHead({
    title: 'Overview',
    sub: 'Everything here describes your latest index.',
    actions: [
      Button({ label: 'Build a context pack', icon: 'pack', href: ctx.href('/pack') }),
      Button({ label: 'Ask about the code', icon: 'search', variant: 'primary', onClick: openSearch }),
    ],
  });
  const subEl = head.querySelector('.sub');

  // ---- shell: the Rail footer and the top-bar pill ------------------------------------------
  call('overview').then((a) => {
    const o = parseOverview(a);
    applyOverview(o);
    if (o.ok && o.project) mount(subEl, 'Everything here describes your latest index of ', h('span', { class: 'mono' }, o.project), '.');
  }, () => {});

  // ---- the three headline cards ---------------------------------------------------------------
  const chipSlot = box('ov-chip');
  const indexBody = box('c g12');
  const indexCard = h('section', { class: 'card kpi ov-kpi', aria: { labelledby: 'ov-index' } },
    box('r ac jb', h('h2', { class: 'lbl', id: 'ov-index' }, 'Index'), chipSlot), indexBody);
  fill(indexBody, {
    job: async () => {
      const [ov, langs] = await Promise.all([call('overview'), settle(loadLanguages(call, has))]);
      return { o: parseOverview(ov), langs: langs.ok ? langs.value : null };
    },
    render: ({ o, langs }) => {
      if (!o.ok) return EmptyState({ title: 'No index yet', text: 'Build one to see what is in this project.', action: { label: 'Set up this project', href: ctx.href('/setup/languages') } });
      const st = STATE_CHIP[indexState(o)];
      mount(chipSlot, h('span', { class: 'chip ' + st.tone, title: st.title }, st.dot ? h('span', { class: 'dot ' + st.dot }) : null, st.label));
      const when = builtAt(o);
      const rows = [];
      if (langs && langs.length) {
        langs.slice(0, 4).forEach((l) => {
          rows.push(box('r ac jb', h('span', { class: 'ink2' }, l.name),
            l.proofKnown
              ? h('span', { class: 'cf ' + (l.compiler ? 'ex' : 'hi'), title: l.compiler ? 'Proved by ' + (l.tools.join(', ') || 'a compiler') + ' in every file.' : l.partial ? 'A compiler read ' + shortShare(l) + ' of its files; the rest is read from the code.' : 'Read from the code itself, not proved by a compiler.' },
                h('i'), l.compiler ? 'Compiler-checked' : l.partial ? 'Compiler-checked · ' + shortShare(l) : 'Parsed')
              : h('span', { class: 'sub sm' }, plural(l.files, 'file'))));
        });
        if (langs.length > 4) rows.push(h('span', { class: 'sub sm' }, 'and ' + plural(langs.length - 4, 'more language')));
      }
      return [
        box('c', h('span', { class: 'big' }, number(o.symbols)),
          h('span', { class: 'sub', title: when ? exactTime(when) : undefined }, 'symbols across ' + plural(o.files, 'file') + (when ? ', refreshed ' + relativeTime(when) : '') + '.')),
        rows.length ? [h('div', { class: 'divider' }), box('c g8', rows)] : null,
      ];
    },
    notAvailable: { enabledBy: 'Turns on when the server registers the overview tool.' },
  });

  const mixBody = box('c g12');
  const mixCard = h('section', { class: 'card kpi ov-kpi', aria: { labelledby: 'ov-mix' } },
    box('r ac jb', h('h2', { class: 'lbl', id: 'ov-mix' }, 'How sure are the answers?')), mixBody);
  fill(mixBody, {
    job: async () => {
      const mix = has('graph') ? await settle(call('graph', { query: SQL.mix })) : null;
      const ov = await settle(call('overview'));
      return { mix: mix && mix.ok ? parseConfidenceMix(mix.value.text) : null, o: ov.ok ? parseOverview(ov.value) : null };
    },
    render: ({ mix, o }) => {
      if (mix && mix.total) {
        const parts = [['exact', 'Exact', 'ex'], ['high', 'High', 'hi'], ['medium', 'Medium', 'me'], ['low', 'Low', 'lo']];
        const label = parts.map(([k, w]) => shareWords(mix[k], mix.total).replace('%', ' percent').replace('<1', 'under 1') + ' ' + w.toLowerCase()).join(', ');
        return [
          box('c', h('span', { class: 'big' }, shareWords(mix.exact, mix.total)), h('span', { class: 'sub' }, 'of links between code were proved by a compiler.')),
          h('div', { class: 'bar l ov-mix', role: 'img', aria: { label } },
            parts.map(([k, , c]) => h('i', { class: c, style: { '--w': (mix.share[k] * 100) + '%' } }))),
          box('r g12 w sm ink2', parts.map(([k, w, c]) => h('span', { class: 'r ac g8' }, h('span', { class: 'cf ' + c + ' ov-cfi' }, h('i')), w + ' ' + shareWords(mix[k], mix.total)))),
        ];
      }
      if (o && o.exactShare !== undefined) {
        return box('c', h('span', { class: 'big' }, percent(o.exactShare)), h('span', { class: 'sub' }, 'of the references this index could bind were proved by a compiler.'));
      }
      return na(undefined, 'Turns on when the server registers the graph tool.');
    },
  });

  // what needs you: the same answers feed the third card and the list, and each source shows as soon as it answers
  const PARSE = {
    policy: parsePolicy, blindspots: parseBlindspots, busfactor: parseBusfactor,
    vulns: (a) => ({ count: a.result && a.result.checked === true && Array.isArray(a.result.findings) ? a.result.findings.length : 0, checked: !!(a.result && a.result.checked === true) }),
  };
  const needs = (() => {
    const listeners = new Set();
    let state = null;
    const emit = () => listeners.forEach((fn) => fn(state));
    const names = Object.keys(PARSE).filter((t) => has(t));
    function start() {
      state = { src: {}, failed: [], waiting: names.slice(), rows: [], none: names.length === 0 };
      emit();
      names.forEach((tool) => settle(call(tool)).then((r) => {
        const src = { ...state.src };
        const failed = state.failed.filter(([t]) => t !== tool);
        if (r.ok) {
          const parsed = PARSE[tool](r.value);
          if (tool !== 'vulns' || parsed.checked) src[tool] = parsed;
          if (tool === 'policy') applyPolicy(parsed);
        } else failed.push([tool, r.error]);
        state = { src, failed, waiting: state.waiting.filter((t) => t !== tool), rows: attentionRows(src), none: false };
        emit();
      }));
    }
    return {
      start,
      refresh: emit,
      subscribe(fn) { listeners.add(fn); if (state) fn(state); return () => listeners.delete(fn); },
    };
  })();
  const NEEDS_NA = 'Turns on when the server registers the blindspots, busfactor or policy tools.';
  // everything asked failed: say what failed, with Retry
  const failedAll = (s) => !s.none && !s.waiting.length && !Object.keys(s.src).length && s.failed.length;
  const errorOf = (s) => ErrorState({ error: s.failed[0][1], onRetry: () => needs.start() });

  const needsBody = box('c g12');
  const needsCard = h('section', { class: 'card kpi ov-kpi', aria: { labelledby: 'ov-needs' } },
    box('r ac jb', h('h2', { class: 'lbl', id: 'ov-needs' }, 'Needs you')), needsBody);
  live(needsBody, {
    subscribe: needs.subscribe,
    render: (s) => {
      if (s.none) return na(undefined, NEEDS_NA);
      if (failedAll(s)) return errorOf(s);
      const rows = s.rows;
      // real totals from the answers, not the rows the list shows
      const t = needsTotals(s.src);
      const stats = [];
      if (s.src.policy) stats.push(t.failing === null ? ['No rules set up', null, '', 'No policy rules exist yet, so none can fail.'] : ['Failing rules', t.failing, 'crit']);
      if (s.src.vulns) stats.push(['Advisories', t.advisories, 'crit']);
      if (s.src.blindspots) stats.push([t.risksAtLeast ? 'Risk findings (at least)' : 'Risk findings', t.risks, 'warn', t.risksAtLeast ? 'At least ' + number(t.risks) + ': some kinds stopped at the detector’s cap.' : undefined]);
      if (s.src.busfactor) stats.push([t.ownershipAtLeast ? 'Ownership gaps (at least)' : 'Ownership gaps', t.ownership, '', 'Folders where one person made the recent changes.']);
      return [
        box('c', h('span', { class: 'big' }, number(rows.length)), h('span', { class: 'sub' }, rows.length === 1 ? 'thing worth a look today, most urgent first.' : 'things worth a look today, most urgent first.')),
        h('div', { class: 'divider' }),
        stats.length ? box('r g16', stats.map(([label, v, tone, title]) => h('div', { class: 'c', title },
          h('span', { class: 'med ov-n ' + (v ? tone : '') }, v === null ? 'None' : number(v)), h('span', { class: 'sub sm' }, label)))) : null,
        s.waiting.length ? h('span', { class: 'sub sm', role: 'status' }, 'Still reading ' + s.waiting.join(', ') + '…') : null,
      ];
    },
  });

  // ---- needs attention ----------------------------------------------------------------------
  const attBody = box('c');
  const attCard = Card({ column: true, label: 'Needs attention' },
    CardHeader({ title: 'Needs attention', sub: 'Newest index · click any row to dig in' }), attBody);
  const attSub = attCard.querySelector('.card-h .sub');
  let showAll = false;
  live(attBody, {
    pad: true,
    subscribe: needs.subscribe,
    render: (s) => {
      if (s.none) return box('pad', na(undefined, NEEDS_NA));
      if (failedAll(s)) return box('pad', errorOf(s));
      const partial = s.failed.length && !s.waiting.length ? box('pad-s', Banner({ tone: 'warn', title: 'Some checks could not run.', actions: [Button({ label: 'Retry', size: 'sm', onClick: () => needs.start() })] }, ' No answer from ' + s.failed.map(([t]) => t).join(', ') + '.')) : null;
      const reading = s.waiting.length ? box('pad', SkeletonLines({ widths: ['55%', '35%'], label: 'Reading ' + s.waiting.join(', ') })) : null;
      if (!s.rows.length && !s.waiting.length) return box('c', partial, box('pad', EmptyState({ title: 'Nothing needs you right now', text: 'No failing rules, untested busy code or lone maintainers were found in the latest index.', action: { label: 'Open health', href: ctx.href('/health') } })));
      const shown = showAll ? s.rows : s.rows.slice(0, 5);
      const hiddenN = s.rows.length - shown.length;
      // a cut list says so in its header: "Showing n of N", and the rest is one click away, in the header too, so the card
      // keeps the mock's height and the overview still fits the window
      const toggle = s.rows.length > 5 ? Button({
        label: showAll ? 'Show fewer' : 'Show all ' + s.rows.length, size: 'sm', variant: 'ghost', class: 'ov-att-all',
        onClick: () => { showAll = !showAll; needs.refresh(); const b = attCard.querySelector('.ov-att-all'); if (b) b.focus(); },
      }) : null;
      mount(attSub, (hiddenN > 0 ? 'Showing ' + shown.length + ' of ' + s.rows.length : 'Newest index') + ' · click any row to dig in', toggle ? ' ' : null, toggle);
      return [
        partial,
        shown.map((r) => Row({
          title: r.title, sub: r.sub, icon: r.icon, iconTone: r.tone, href: scopedHref(ctx, r.route, r.query), class: 'ov-att',
          trailing: h('span', { class: 'lnk' }, r.label),
        })),
        reading,
      ];
    },
  });
  needs.start();

  // ---- where changes are happening ---------------------------------------------------------------
  const whereBody = box('c f1');
  const whereCard = Card({ column: true, label: 'Where changes are happening', class: 'f1' },
    CardHeader({ title: scope ? 'Where changes are happening in ' + scope : 'Where changes are happening', sub: h('span', { class: 'ov-barnote' }, 'Bars show recent change'), actions: h('a', { class: 'lnk sm', href: scopedHref(ctx, '/folders') }, 'Open folders & modules') }), whereBody);
  fill(whereBody, {
    pad: true,
    job: async () => {
      const hot = has('hotspots') ? await settle(call('hotspots', { limit: 50 })) : null;
      const files = hot && hot.ok ? parseHotspots(hot.value) : null;
      const summary = hot && hot.ok ? parseHotspotsSummary(hot.value) : null;
      if (has('structure')) {
        const st = await settle(call('structure', { depth: 2, owners: false, ...(scope ? { path: scope } : {}) }));
        if (st.ok) {
          const folders = parseStructure(st.value);
          if (folders.length) return { rows: rankChangeFolders(folders, files), summary: files ? summary : null, source: 'structure' };
        }
      }
      if (!hot) throw new ToolNotRegisteredError('This tool is not registered on this server.', { tool: 'hotspots', status: 404 });
      if (!hot.ok) throw hot.error;
      return { rows: foldersFromHotspots(files).map((f) => ({ path: f.folder, files: f.files, risk: f.level.toLowerCase(), share: f.share })), summary, source: 'hotspots' };
    },
    render: ({ rows, summary, source }) => {
      if (!rows.length) return box('pad', EmptyState({ title: 'No recent changes to show', text: 'The history this server can read has no changed files in the index.', action: { label: 'Open folders & modules', href: ctx.href('/folders') } }));
      if (summary) whereCard.querySelector('.ov-barnote').title = 'From the ' + plural(summary.ranked, 'most-changed file') + ' in the last ' + plural(summary.commits, 'commit') + '.';
      const tone = { high: 'crit', medium: 'warn', low: '' };
      const word = (r) => (r ? r[0].toUpperCase() + r.slice(1) : '');
      return [
        rows.map((f) => {
          const isRoot = f.path === '.' || f.path.startsWith('(');
          return h('a', { class: 'row-i ov-folder', href: isRoot ? ctx.href('/folders') : ctx.href('/folders', { focus: f.path }) },
            icon('folder', { class: 'ov-ic' }),
            h('span', { class: 'mono f1 ell', title: isRoot ? 'The project root' : f.path }, isRoot ? '(project root)' : f.path),
            f.share === null ? null : h('div', { class: 'bar ov-bar', role: 'meter', aria: { label: 'Recent change, relative to the busiest folder', valuemin: 0, valuemax: 100, valuenow: Math.round(f.share * 100) } }, h('i', { style: { '--w': (f.share * 100) + '%' } })),
            h('span', { class: 'tnum ov-files' }, plural(f.files, 'file')),
            f.risk ? Chip({ label: word(f.risk), tone: tone[f.risk], class: 'ov-level', title: source === 'structure' ? 'Risk, relative to the folders listed' : 'Change level, relative to the busiest folder shown' }) : null);
        }),
      ];
    },
    notAvailable: { enabledBy: 'Turns on when the server registers the structure or hotspots tool.' },
  });

  // ---- the right-hand column: needs the per-user store and the event log ---------------------------
  // each says what is not available, so the three headings are not one name repeated
  const soon = (title, what, enabledBy, cls) => Card({ column: true, label: title, class: cls }, CardHeader({ title }),
    box('pad', EmptyState({ icon: 'settings', title: what + ' not available on this server', text: enabledBy, headingLevel: 3 })));

  const el = Page({ class: 'ov' },
    head,
    box('grid ov-kpis', indexCard, mixCard, needsCard),
    box('r g16 st fill ov-main',
      box('c g16 f1', attCard, whereCard),
      box('c g16 ov-side',
        soon('Pick up where you left off', 'Your history is', 'Turns on when the server keeps a per-user history.'),
        soon('Saved views', 'Saved views are', 'Turns on when the server keeps a per-user store.'),
        soon('Since you last looked', 'Changes since your last visit are', 'Turns on when the server records index and rule events.', 'f1'))));
  return { el };
}
