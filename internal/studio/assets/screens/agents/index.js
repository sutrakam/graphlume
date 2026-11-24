// Agent activity: what agents ask GraphLume (usage from the `stats` tool), what it saves them, how they are connected.
//   #/agents?tab=activity   usage per tool since the server started (stats)
//   #/agents?tab=savings    Not available: needs the savings backend
//   #/agents?tab=setup      agent detection is Not available; connect and test are writes (hidden unless writes are on)
import { h, mount } from '../../core/h.js';
import { loadCss } from '../../core/css.js';
import { isAbort, ToolNotRegisteredError } from '../../core/api.js';
import { number, plural, exactTime } from '../../core/format.js';
import {
  Page, PageHead, Card, CardHeader, Button, Table, EmptyState, NotAvailable, ErrorState, Segmented, SkeletonLines,
} from '../../components/index.js';
import { loadInto } from '../health/panel.js';
import { parseStats, formatMs, askedWords } from './parse.js';

export const title = 'Agent activity';

const TABS = ['activity', 'savings', 'setup'];
const IDBASE = 'ag';

/** True unless the capability probe worked and the tool is not in it. */
function offered(ctx, name) { return !(ctx.caps && ctx.caps.ok) || ctx.hasTool(name); }

export default async function agents(ctx) {
  await loadCss(new URL('./agents.css', import.meta.url));

  let current = ctx;
  let tab = tabOf(ctx);
  let statsPromise = null;
  const panel = h('div', { class: 'ag-panel f1 c', role: 'tabpanel' });

  const tabs = Segmented({ tabs: true,
    label: 'Agent activity views', idBase: IDBASE, selected: tab,
    items: [
      { id: 'activity', label: 'Live activity', href: ctx.href('/agents', { tab: 'activity' }) },
      { id: 'savings', label: 'Savings', href: ctx.href('/agents', { tab: 'savings' }) },
      { id: 'setup', label: 'Connect agents', href: ctx.href('/agents', { tab: 'setup' }) },
    ],
  });

  const el = Page({ class: 'ag-page' },
    PageHead({ title: 'Agent activity', sub: 'What your coding agents ask GraphLume, how much it saves them, and how they’re connected.', actions: tabs }),
    panel);

  function tabOf(c) { const t = c.query && c.query.tab; return TABS.includes(t) ? t : 'activity'; }

  /** One stats call shared by the tabs; "Refresh" takes a new one. */
  function stats(fresh) {
    if (!statsPromise || fresh) {
      if (!offered(current, 'stats')) statsPromise = Promise.reject(new ToolNotRegisteredError('This tool is not registered on this server.', { tool: 'stats', status: 404 }));
      else statsPromise = current.ask('stats', {}, { strict: true }).then(parseStats);
      const mine = statsPromise;
      mine.catch(() => { if (statsPromise === mine) statsPromise = null; }); // a failed call is not kept: Retry asks again
    }
    return statsPromise;
  }

  function show() {
    tabs.setSelected(tab);
    panel.id = `${IDBASE}-panel-${tab}`;
    panel.setAttribute('aria-labelledby', `${IDBASE}-tab-${tab}`);
    if (tab === 'savings') mount(panel, Savings());
    else if (tab === 'setup') mount(panel, Setup());
    else mount(panel, Activity());
  }

  // ---- Live activity -----------------------------------------------------------------------------
  function Activity() {
    const body = h('div', { class: 'ag-body c f1' });
    let go = () => {};
    const refreshBtn = Button({ label: 'Refresh', icon: 'refresh', size: 'sm', onClick: () => { statsPromise = null; go(); } });
    const card = Card({ column: true, class: 'f1 ag-card', label: 'Usage since the server started' },
      h('div', { class: 'card-h' },
        h('div', { class: 'card-h-title' }, h('h2', { class: 'h2' }, 'Calls since the server started'), h('span', { class: 'sub sm' }, 'Most calls first')),
        h('div', { class: 'card-h-actions' }, h('span', { class: 'sub sm' }, 'Answers are bounded, so a popular function never floods an agent\u2019s context.'), refreshBtn)),
      body);
    go = loadInto(body, {
      run: () => stats(false),
      skeleton: () => h('div', { class: 'pad' }, SkeletonLines({ widths: ['100%', '90%', '80%', '70%'] })),
      notAvailable: { enabledBy: 'Turns on when the server registers the stats tool.' },
      center: true,
      render: (s) => renderStats(s),
    });
    return card;
  }

  function renderStats(s) {
    if (!s) return h('div', { class: 'pad' }, ErrorState({ title: 'The usage figures could not be read.', text: 'The stats tool answered in a form this screen does not understand.', tool: 'stats' }));
    if (!s.tools.length) {
      return h('div', { class: 'pad c f1' }, EmptyState({
        caption: 'Nothing yet', icon: 'agents', title: 'No calls since this server started',
        text: 'Ask a question from an agent or from Studio and it shows here.', center: true,
      }));
    }
    const foot = [];
    foot.push(plural(s.calls === null ? s.tools.reduce((n, t) => n + t.calls, 0) : s.calls, 'call') + ', ' + number(s.failures || 0) + ' failed'
      + (s.answerTokens !== null ? ', answers of about ' + number(s.answerTokens) + ' tokens' : '') + ' since the server started'
      + (s.since ? ' (' + exactTime(s.since) + ')' : '') + '. Counts cover every caller, not one conversation.');
    if (s.citedFiles && s.citedFiles.tokens !== null) {
      foot.push('The files these answers named total about ' + number(s.citedFiles.tokens) + ' tokens if read whole. That is an upper bound on reading them instead, not a saving.');
    }
    foot.push('Token figures are estimates (bytes divided by 4).');
    return [
      h('div', { class: 'tbl-wrap' }, Table({
        caption: 'Calls per tool since the server started', rowKey: (t) => t.tool,
        // The mock's columns in its order, where the server has the data: What it asked, then Answer size. When, Agent
        // and Reading files instead need a per-call log and an estimate this server does not keep, so they are not drawn.
        // Calls sits between them; failures and time go with the row they belong to.
        columns: [
          { key: 'asked', label: 'What it asked', render: (t) => h('span', { class: 'r ac g8 w' },
            h('span', null, askedWords(t.tool)), h('span', { class: 'mono sub sm' }, t.tool),
            t.failed ? h('span', { class: 'sm crit-ink' }, number(t.failed) + ' failed') : null) },
          { key: 'calls', label: 'Calls', align: 'right', render: (t) => h('span', { class: 'tnum' }, number(t.calls)) },
          { key: 'tokens', label: 'Answer size', align: 'right', render: (t) => h('span', {
            class: 'tnum',
            title: [t.answerBytes === null ? '' : number(t.answerBytes) + ' bytes', t.timeMs === null ? '' : formatMs(t.timeMs) + ' in all', t.slowestMs === null ? '' : 'slowest call ' + formatMs(t.slowestMs)].filter(Boolean).join('; ') || null,
          }, t.answerTokens === null ? '–' : number(t.answerTokens) + ' tokens') },
        ],
        rows: s.tools,
      })),
      h('div', { class: 'ag-foot c g4' }, foot.map((t) => h('span', { class: 'sub sm' }, t))),
    ];
  }

  // ---- Savings -----------------------------------------------------------------------------------
  function Savings() {
    return Card({ column: true, class: 'f1', label: 'Savings' },
      CardHeader({ title: 'Savings' }),
      h('div', { class: 'pad c f1 jc' }, NotAvailable({ enabledBy: 'Turns on with the savings backend: GraphLume reports usage only, so no saving can be shown yet.', center: true })));
  }

  // ---- Connect agents ----------------------------------------------------------------------------
  function Setup() {
    const left = Card({ column: true, class: 'f1', label: 'Agents on this computer' },
      CardHeader({ title: 'Agents on this computer' }),
      h('div', { class: 'pad c f1 jc' }, NotAvailable({ enabledBy: 'Turns on when the server can detect coding agents on this computer (an agent-detection tool).', center: true })));
    const sideBody = h('div', { class: 'c g12' });
    const side = h('aside', { class: 'ag-side c g16', aria: { label: 'Agent tool access' } },
      Card({ pad: true, class: 'c g12', label: 'How much should agents see?' }, h('span', { class: 'lbl' }, 'How much should agents see?'), sideBody));
    loadInto(sideBody, {
      run: () => stats(false),
      skeleton: () => SkeletonLines({ widths: ['60%', '90%'] }),
      notAvailable: { enabledBy: 'Turns on when the server registers the stats tool.' },
      render: (s) => {
        const d = s && s.definitions;
        const kids = [];
        if (current.writes) {
          kids.push(Segmented({ label: 'Tool set for agents', items: [{ id: 'minimal', label: 'Minimal' }, { id: 'standard', label: 'Standard' }, { id: 'full', label: 'Full' }], selected: d && d.profile ? d.profile : 'full', fit: true }));
        }
        if (d && d.profile) {
          kids.push(h('span', { class: 'sub' }, 'This server shows agents the ', h('b', null, d.profile), ' set' + (d.tools !== null ? ': ' + plural(d.tools, 'tool') + '.' : '.')));
          if (d.tokensPerRequest !== null) kids.push(h('span', { class: 'sub' }, 'Their definitions cost about ' + number(d.tokensPerRequest) + ' tokens on every request, so a smaller set keeps an agent’s context small.'));
        } else kids.push(h('span', { class: 'sub' }, 'The server did not report which tools it offers agents.'));
        return kids;
      },
    });
    return h('div', { class: 'r g16 st fill' }, left, side);
  }

  // ---- lifecycle ---------------------------------------------------------------------------------
  show();
  return {
    el,
    update(c) {
      current = c;
      const t = tabOf(c);
      if (t !== tab) { tab = t; show(); }
    },
  };
}
