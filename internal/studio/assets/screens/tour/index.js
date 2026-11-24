// Guided tour and decisions: #/tour/<id>/<n>. One tour exists: the entry points of the code and what each calls,
// from the read-only `tour` tool (the same document as `graphlume tour --json`). The code excerpt of a step comes from
// `definition`. Decisions come from the `adr` tool. Both tools show Not available until the server registers them.
import { h, mount } from '../../core/h.js';
import { loadCss } from '../../core/css.js';
import { isAbort, ToolNotRegisteredError } from '../../core/api.js';
import { plural, fileLine, pathNodes } from '../../core/format.js';
import {
  Page, PageHead, Card, CardHeader, Button, Chip, Table, ConfidenceBadge, EmptyState, NotAvailable, ErrorState, SkeletonLines, Skeleton,
} from '../../components/index.js';
import { icon } from '../../core/icons.js';
import { loadInto } from '../health/panel.js';
import { spansOf } from '../../components/code-block.js';
import { TOUR_ID, parseTour, describeStop, parseDefinition, highlightLine, parseAdrs, adrLabel, adrTone } from './parse.js';

export const title = 'Guided tour';

function offered(ctx, name) { return !(ctx.caps && ctx.caps.ok) || ctx.hasTool(name); }
const stepHref = (ctx, n) => ctx.href(['tour', TOUR_ID, String(n)]);

// The tour is the same for every step: keep the answer for a few seconds so moving between steps does not refetch it.
let tourCache = null;
function getTour(ctx) {
  if (tourCache && Date.now() - tourCache.at < 10_000) return tourCache.promise;
  const promise = ctx.ask('tour', {}).then((a) => {
    if (a.is_error) throw new Error(a.text || 'The tour tool reported an error.');
    const t = parseTour(a.result && typeof a.result === 'object' ? a.result : null);
    if (!t) throw new Error('The tour tool answered in a form this screen does not read.');
    return t;
  });
  tourCache = { at: Date.now(), promise };
  promise.catch(() => { if (tourCache && tourCache.promise === promise) tourCache = null; });
  return promise;
}

let adrCache = null;
function getAdrs(ctx) {
  if (adrCache && Date.now() - adrCache.at < 10_000) return adrCache.promise;
  const promise = ctx.ask('adr', {}).then((a) => {
    if (a.is_error) throw new Error(a.text || 'The adr tool reported an error.');
    return parseAdrs(a.result && typeof a.result === 'object' ? a.result : null);
  });
  adrCache = { at: Date.now(), promise };
  promise.catch(() => { if (adrCache && adrCache.promise === promise) adrCache = null; });
  return promise;
}

export default async function tour(ctx) {
  await loadCss(new URL('./tour.css', import.meta.url));

  // #/tour and #/tour/<unknown> go to the one tour that exists.
  const id = ctx.params && ctx.params.id;
  if (!id) {
    ctx.navigate('/tour/' + TOUR_ID + '/1', {}, { replace: true });
    return Page({}, PageHead({ title: 'Guided tour' }));
  }

  const body = h('div', { class: 'ts-body r g16 st' });
  const headSlot = h('div', { class: 'slot' });
  const el = Page({ class: 'ts-page' }, headSlot, body);
  mount(headSlot, PageHead({ title: 'Guided tour', sub: 'A reading order: entry points first, then what each one calls.' }));
  // The heading element stays the same so the focus the router gave it is kept when the title is refined.
  const setHead = (titleText, sub) => { headSlot.querySelector('h1').textContent = titleText; headSlot.querySelector('.sub').textContent = sub; };

  if (!offered(ctx, 'tour')) {
    mount(body, Card({ column: true, class: 'f1', label: 'Guided tour' },
      h('div', { class: 'pad c f1 jc' }, NotAvailable({ enabledBy: 'Turns on when the server registers the tour tool.', center: true }))));
    return { el };
  }

  mount(body, TourSkeleton());
  load();
  return { el };

  async function load() {
    let t;
    try { t = await getTour(ctx); } catch (err) {
      if (isAbort(err)) return;
      mount(body, h('div', { class: 'f1' }, err instanceof ToolNotRegisteredError
        ? Card({ column: true, class: 'f1' }, h('div', { class: 'pad c f1 jc' }, NotAvailable({ enabledBy: 'Turns on when the server registers the tour tool.', center: true })))
        : ErrorState({ error: err, tool: 'tour', onRetry: () => { mount(body, TourSkeleton()); load(); } })));
      return;
    }
    if (id !== TOUR_ID) {
      mount(body, Card({ column: true, class: 'f1' }, h('div', { class: 'pad c f1 jc' },
        EmptyState({ caption: 'Not found', icon: 'tour', title: 'There is no tour called “' + id + '”', text: 'The server offers one tour: the entry points of the code.', action: { label: 'Open the tour', href: stepHref(ctx, 1) }, center: true }))));
      return;
    }
    const total = t.stops.length;
    setHead('Guided tour: entry points', 'A reading order: entry points first, then what each one calls. ' + plural(total, 'step') + '.');
    if (!total) {
      mount(body, Card({ column: true, class: 'f1' }, h('div', { class: 'pad c f1 jc' },
        EmptyState({ caption: 'Nothing yet', icon: 'tour', title: 'The index has no entry points to tour', text: 'A tour starts from HTTP routes with a bound handler and main functions. Index a service to get one.', center: true }))));
      return;
    }
    const n = Math.min(Math.max(parseInt(ctx.params.n, 10) || 1, 1), total);
    if (String(n) !== String(ctx.params.n) && ctx.params.n !== undefined) {
      // A step that does not exist goes to the nearest one, and says so rather than silently showing another step.
      ctx.toast('There is no step ' + ctx.params.n + ' in this tour. Showing step ' + n + ' of ' + total + '.', { tone: 'warn' });
      ctx.navigate('/tour/' + TOUR_ID + '/' + n, {}, { replace: true });
      return;
    }
    const stop = t.stops[n - 1];
    ctx.setTrail(['Overview', 'Guided tour', 'Step ' + n + ' · ' + stop.entry]);
    ctx.setTitle('Step ' + n + ' · ' + stop.entry + ' · Guided tour');
    mount(body, Steps(t, n), Current(t, n, stop), Aside());
  }

  // ---- steps list --------------------------------------------------------------------------------
  function Steps(t, n) {
    return h('nav', { class: 'card c ts-steps', aria: { label: 'Tour steps' } },
      h('div', { class: 'card-h' }, h('span', { class: 'h2' }, plural(t.stops.length, 'step')), h('span', { class: 'sub sm' }, 'Step ' + n)),
      h('div', { class: 'ts-list' }, t.stops.map((s) => {
        const on = s.n === n;
        return h('a', { class: 'row-i ts-row' + (on ? ' on' : ''), href: stepHref(ctx, s.n), aria: { current: on ? 'step' : undefined }, title: s.entry + ' ' + s.where },
          h('span', { class: 'ico-b ts-num' + (on ? ' acc' : '') }, String(s.n)),
          h('span', { class: 'row-main' }, h('span', { class: 'row-title' }, s.entry), h('span', { class: 'row-sub' }, s.where)));
      })));
  }

  // ---- current step ------------------------------------------------------------------------------
  function Current(t, n, stop) {
    const code = h('div', { class: 'ts-code-slot' });
    const total = t.stops.length;
    const next = t.stops[n] || null;
    const prev = n > 1 ? stepHref(ctx, n - 1) : null;
    loadCode(code, stop);
    return h('section', { class: 'f1 c g12 ts-main', aria: { label: 'Step ' + n + ' of ' + total + ': ' + stop.entry } },
      h('div', { class: 'c g4' },
        h('span', { class: 'lbl' }, 'Step ' + n + ' of ' + total),
        h('h2', { class: 'ts-title' }, stop.entry),
        h('p', { class: 'ts-text', title: describeStop(stop) }, describeStop(stop))),
      code,
      h('div', { class: 'r ac jb ts-nav' },
        prev ? Button({ label: 'Previous step', icon: 'chevronLeft', href: prev }) : Button({ label: 'Previous step', icon: 'chevronLeft', disabled: true }),
        h('span', { class: 'sub sm' }, next ? 'Next: ' + next.entry + ' \u00b7 ' + next.path.split('/').slice(-2).join('/') : 'This is the last step'),
        next ? Button({ label: 'Next step', variant: 'primary', href: stepHref(ctx, n + 1) }, icon('chevronRight', { size: 's' })) : h('span', { class: 'ts-nav-end' })),
      stop.steps.length ? Calls(stop) : null);
  }

  function loadCode(slot, stop) {
    mount(slot, Card({ pad: true }, SkeletonLines({ widths: ['70%', '90%', '60%', '80%'], label: 'Loading the source' })));
    const frame = (inner) => h('div', { class: 'code ts-code', role: 'region', tabindex: 0, aria: { label: 'Source of ' + stop.entry } },
      h('div', { class: 'r ac jb ts-code-h' }, h('span', { class: 'mono' }, stop.path),
        h('a', { class: 'lnk', href: ctx.href(['symbol', stop.entry], { path: stop.path }) }, 'Open symbol page')),
      inner);
    if (!offered(ctx, 'definition')) { mount(slot, frame(h('p', { class: 'ts-code-note' }, 'The server has no definition tool, so the source cannot be shown.'))); return; }
    ctx.ask('definition', { name: stop.entry, path: stop.path, ...(stop.line ? { line: stop.line } : {}) }, { strict: true }).then((a) => {
      const d = parseDefinition(a);
      if (!d) { mount(slot, frame(h('p', { class: 'ts-code-note' }, 'The index holds no source excerpt for ' + stop.entry + ' at ' + fileLine(stop.path, stop.line) + '.'))); return; }
      mount(slot, frame([
        d.lines.map((l, i) => h('div', { class: 'cl' + (i === 0 ? ' hl' : '') }, h('span', { class: 'ln', aria: { hidden: true } }, l.n ?? ''), h('span', null, ...spansOf(highlightLine(l.text))))),
        h('p', { class: 'ts-code-note' }, 'An excerpt from the index, bounded by the server. Open the symbol page for the whole definition.'),
      ]));
    }, (err) => {
      if (isAbort(err)) return;
      mount(slot, Card({ pad: true }, ErrorState({ error: err, onRetry: () => loadCode(slot, stop) })));
    });
  }

  function Calls(stop) {
    return Card({ column: true, label: 'What it calls', class: 'ts-calls' },
      CardHeader({ title: 'What it calls', sub: plural(stop.steps.length, 'call') }),
      h('div', { class: 'tbl-wrap ts-calls-body' }, Table({
        caption: 'What ' + stop.entry + ' calls', dense: true, rowKey: (s, i) => i + ':' + s.name,
        columns: [
          { key: 'name', label: 'Call', render: (s) => h('span', { class: 'ts-call', style: { '--d': String(s.depth - 1) } }, h('a', { class: 'lnk mono', href: ctx.href(['symbol', s.name]) }, s.name)) },
          { key: 'depth', label: 'Level', render: (s) => h('span', { class: 'tnum' }, s.depth === 1 ? 'Direct' : 'Level ' + s.depth) },
          { key: 'conf', label: 'How sure', render: (s) => (s.confidence ? ConfidenceBadge({ grade: s.confidence }) : '–') },
          { key: 'at', label: 'Called at', mono: true, render: (s) => h('span', { class: 'ink2' }, ...pathNodes(fileLine(s.path, s.line))) },
        ],
        rows: stop.steps,
      })));
  }

  // ---- decisions and lessons ---------------------------------------------------------------------
  function Aside() {
    const decBody = h('div', { class: 'c' });
    const chip = h('span', { class: 'ts-chip' });
    const dec = Card({ column: true, label: 'Decisions' }, h('div', { class: 'card-h' }, h('h2', { class: 'h2' }, 'Decisions'), chip), decBody);
    if (!offered(ctx, 'adr')) {
      mount(decBody, h('div', { class: 'pad' }, NotAvailable({ enabledBy: 'Turns on when the server registers the adr tool.' })));
    } else {
      loadInto(decBody, {
        run: () => getAdrs(ctx),
        skeleton: () => h('div', { class: 'pad' }, SkeletonLines({ widths: ['80%', '60%'] })),
        notAvailable: { enabledBy: 'Turns on when the server registers the adr tool.' },
        render: (adrs) => {
          mount(chip, Chip({ label: plural(adrs.length, 'decision'), title: 'Decision records are not linked to code: every record in the repository is listed.' }));
          if (!adrs.length) return h('div', { class: 'pad' }, h('p', { class: 'sub' }, 'The repository holds no decision records.'));
          return adrs.map((a) => h('div', { class: 'row-i ts-adr' },
            a.status ? Chip({ label: a.status.charAt(0).toUpperCase() + a.status.slice(1), tone: adrTone(a.status) }) : null,
            h('span', { class: 'row-main' },
              h('span', { class: 'row-title' }, (adrLabel(a) ? adrLabel(a) + ' \u00b7 ' : '') + a.title),
              a.summary ? h('span', { class: 'row-sub ts-wrap' }, a.summary) : null,
              h('span', { class: 'row-sub mono ts-wrap' }, a.path + (a.date ? ' \u00b7 ' + a.date : '')))));
        },
      });
    }
    const les = Card({ column: true, label: 'Lessons learned' }, CardHeader({ title: 'Lessons learned' }),
      h('div', { class: 'pad' }, NotAvailable({ enabledBy: 'Turns on when the server stores lessons learned and links them to code.' })));
    return h('aside', { class: 'c g16 ts-aside', aria: { label: 'Decisions and lessons for this step' } }, dec, les);
  }
}

function TourSkeleton() {
  const sk = (w, hgt) => Skeleton({ width: w, height: hgt });
  return [
    h('div', { class: 'card c ts-steps pad g12', role: 'status', aria: { busy: true } }, h('span', { class: 'sr-only' }, 'Loading the tour'), sk('60%'), sk('90%'), sk('80%'), sk('85%')),
    h('div', { class: 'f1 c g12' }, sk('120px'), sk('40%', '24px'), sk('90%'), sk('100%', '160px')),
  ];
}
