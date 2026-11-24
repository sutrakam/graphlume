// Services map: the services of an estate and the links between them. Route #/services?link=<id>&show=calls|tables
// Reads: estate (action 'links') when an estate is configured; otherwise endpoints, for a map of this workspace's own
// services (found from the folders that hold routes). The estate tool exists only when an estate is configured.
import { scopePrefix } from '../navigation/scope.js';
import { h, mount } from '../../core/h.js';
import { loadCss } from '../../core/css.js';
import { dataOf, isAbort, ToolNotRegisteredError } from '../../core/api.js';
import { number, plural, relativeTime, exactTime } from '../../core/format.js';
import { Button, Chip, Card, Row, Segmented, EmptyState, NotAvailable, ErrorState, SkeletonLines, ConfidenceBadge, CodeBlock } from '../../components/index.js';
import { parseEstate, parseWorkspace, memberNote, layoutNodes, gradeRank } from './parse.js';
import { readAllPages } from '../data/parse.js';

export const title = 'Services';

const SHOW = [
  { id: 'all', label: 'Calls and tables' },
  { id: 'calls', label: 'Calls only' },
  { id: 'tables', label: 'Shared tables only' },
];
const EXAMPLE = ['members:', '  - name: web', '    index: web/.graphlume/index.db', '  - name: orders', '    index: orders/.graphlume/index.db'];
const EDGE_PAGE = 200;
const SHOWN_EVIDENCE = 6;
const ROUTE_PAGES = 100; // 100 pages of up to 200 routes: far past any workspace measured so far

export default async function services(ctx) {
  await loadCss(new URL('./services.css', import.meta.url));
  const root = h('div', { class: 'svc' });
  const heading = h('h1', { class: 'sr-only' }, 'Services map');
  const el = h('div', { class: 'svc-wrap' }, heading, root);
  let state = null; // { estate | workspace, readAt }
  let showAll = false;

  const timer = setTimeout(() => mount(root, h('div', { class: 'svc-main f1 pad' }, SkeletonLines({ widths: ['40%', '70%', '55%'], label: 'Loading the services map' }))), 150);
  load();
  return { el, update, destroy: () => clearTimeout(timer) };

  function update(next) { ctx = next; if (state) draw(); }

  async function load() {
    try {
      if (ctx.hasTool('estate')) {
        const all = { summary: '', notes: [], items: [], page: null };
        let offset = 0;
        for (let i = 0; i < 5; i += 1) {
          const data = dataOf(await ctx.ask('estate', { action: 'links', limit: EDGE_PAGE, offset }, { strict: true }));
          all.summary = data.summary || all.summary;
          all.notes = data.notes || all.notes;
          all.items = all.items.concat(data.items || []);
          all.page = data.page || null;
          if (!data.page || all.items.length >= data.page.total || !(data.items || []).length) break;
          offset = data.page.next_offset || all.items.length;
        }
        state = { kind: 'estate', data: parseEstate(all), readAt: new Date() };
      } else if (ctx.hasTool('endpoints')) {
        state = { kind: 'workspace', data: parseWorkspace(await allRoutes()), readAt: new Date() };
      } else {
        clearTimeout(timer);
        mount(root, h('div', { class: 'svc-main f1 pad c g16' }, stateHead(), NotAvailable({ feature: 'Services map', enabledBy: 'Turns on when the server registers the estate tool, or the endpoints tool for a map of this workspace.' })));
        return;
      }
      clearTimeout(timer);
      draw();
    } catch (err) {
      if (isAbort(err)) return;
      clearTimeout(timer);
      // the error keeps the page's heading, so a person (and a screen reader) still knows which screen failed
      mount(root, h('div', { class: 'svc-main f1 pad c g16' }, stateHead(), err instanceof ToolNotRegisteredError
        ? NotAvailable({ feature: 'Services map', enabledBy: 'Turns on when the server registers the estate tool.' })
        : ErrorState({ error: err, onRetry: () => { mount(root); load(); } })));
    }
  }

  function stateHead() { return h('h2', { class: 'h2' }, 'Services map'); }

  /**
   * Every route of the workspace, page by page: one page answers at most 200 rows (fewer when the rows are long), and a map
   * drawn from the first page alone would leave services out and count them wrong. Stops at ROUTE_PAGES pages and says so.
   */
  async function allRoutes() {
    // pages after the first are asked several at a time (the server answers each from one scan of the routes)
    let head = null;
    const got = await readAllPages(async (offset) => {
      const data = dataOf(await ctx.ask('endpoints', { limit: 200, offset, ...(scopePrefix(ctx) ? { within: scopePrefix(ctx) } : {}) }, { strict: true }));
      if (!offset) head = data;
      const page = data && data.page;
      return { rows: (data && data.items) || [], total: page ? page.total : ((data && data.items) || []).length, paged: !!page };
    }, { concurrency: 6, maxPages: ROUTE_PAGES });
    return { summary: (head && head.summary) || '', notes: (head && head.notes) || [], items: got.rows, page: { total: got.total, returned: got.rows.length, offset: 0 } };
  }

  function draw() {
    const isEstate = state.kind === 'estate';
    const d = state.data;
    const show = SHOW.some((s) => s.id === ctx.query.show) ? ctx.query.show : 'all';
    const pairs = isEstate && show !== 'tables' ? d.pairs : [];
    const tables = isEstate && show !== 'calls' ? d.tables : [];
    const links = [...pairs, ...tables];
    const wanted = ctx.query.link;
    const selected = links.find((l) => l.id === wanted) || null;
    const current = isEstate ? (selected || links[0] || null) : null;
    ctx.setTrail([{ label: 'Overview' }, { label: 'Services' }, ...(current ? [{ label: linkTitle(current) }] : [])]);
    mount(root, h('section', { class: 'svc-main f1 c', 'aria-label': 'Services map' }, toolbar(isEstate, show), canvas(isEstate, d, pairs, tables, current)), inspector(isEstate, d, links, current));
  }

  function toolbar(isEstate, show) {
    return h('div', { class: 'svc-bar r ac jb g12' },
      isEstate
        ? Segmented({ label: 'What to draw', items: SHOW.map((s) => ({ id: s.id, label: s.label, href: ctx.href('/services', { ...ctx.query, show: s.id === 'all' ? null : s.id, link: null }) })), selected: show })
        : h('span', { class: 'sub sm' }, 'Drawn from the routes in this workspace'),
      h('div', { class: 'r ac g8' },
        h('span', { class: 'sub sm', title: exactTime(state.readAt) }, (isEstate ? 'Links' : 'Routes') + ' read ' + relativeTime(state.readAt)),
        isEstate ? Button({ label: 'Refresh links', icon: 'refresh', size: 'sm', onClick: () => { mount(root); load(); } }) : null));
  }

  // ---- canvas ----------------------------------------------------------------------------------

  function canvas(isEstate, d, pairs, tables, current) {
    const nodes = isEstate ? d.nodes : d.nodes.map((n) => ({ name: n.name, folder: n.folder, routes: n.routes, withHandler: n.withHandler }));
    const edges = pairs.map((p) => ({ from: p.from, to: p.to }));
    const ties = tables.flatMap((t) => tablePairs(t.members).map(([a, b]) => ({ a, b })));
    const L = layoutNodes(nodes, edges, ties, { y0: 40 });
    const lit = new Set(current ? (current.members || [current.from, current.to]) : []);

    const used = new Map(); // unordered pair -> how many lines already drawn there, to fan them apart
    const slot = (a, b) => { const k = [a, b].sort().join('|'); const n = used.get(k) || 0; used.set(k, n + 1); return n; };
    const drawn = [
      ...pairs.map((p) => ({ link: p, a: p.from, b: p.to, kind: 'pair', slot: slot(p.from, p.to) })),
      ...tables.flatMap((t) => tablePairs(t.members).map(([a, b]) => ({ link: t, a, b, kind: 'table', slot: slot(a, b) }))),
    ];
    const lines = drawn.map((e) => edgeNode(e, L.pos, current && current.id));

    const svg = h('svg', { viewBox: '0 0 ' + L.width + ' ' + L.height, width: L.width, height: L.height, preserveAspectRatio: 'xMinYMin meet', class: 'svc-svg', role: 'group', aria: { label: isEstate ? plural(nodes.length, 'service') + ' and the links between them' : plural(nodes.length, 'service') + ' of this workspace' } },
      h('defs', null, ['exact', 'high', 'medium', 'low'].map((g) => h('marker', { id: 'svc-mk-' + g, viewBox: '0 0 10 10', refX: 8, refY: 5, markerWidth: 7, markerHeight: 7, orient: 'auto' }, h('path', { d: 'M1 1l8 4-8 4z', class: 'svc-mk-' + g })))),
      lines,
      nodes.map((n) => nodeNode(n, L.pos[n.name], lit.has(n.name), isEstate)));

    if (!nodes.length) {
      // nothing to draw: say why and offer the one thing that helps, instead of an empty dotted canvas
      return h('div', { class: 'svc-canvas dotbg svc-empty' }, EmptyState({
        icon: 'services', center: true,
        title: isEstate ? 'The estate has no members to draw' : 'No services found in this workspace',
        text: isEstate
          ? 'The estate file was read but lists no repository with an index. Add members to it, then refresh.'
          : 'The map is drawn from the folders that hold web routes, and the index found no route. Check which frameworks route discovery covers on Routes and data.',
        action: isEstate ? { label: 'Refresh links', onClick: () => { mount(root); load(); } } : { label: 'Open routes and data', href: ctx.href('/data') },
      }));
    }
    const shown = h('div', { class: 'svc-scroll' }, svg);
    const seeing = isEstate
      ? [plural(d.nodes.length, 'service'), ' and ', plural(d.pairs.length + d.tables.length, 'link'), ' (', plural(d.pairs.length, 'call link'), ', ', plural(d.tables.length, 'shared table'), '). Click a line to see why.']
      : [plural(d.nodes.length, 'service'), ' with ', plural(d.total, 'route'), d.unhandled ? ` (${number(d.unhandled)} without a handler)` : '', ', found from the folders that hold routes. Links need an estate.',
        d.all > d.total ? ` Showing ${number(d.total)} of ${number(d.all)} routes.` : ''];
    const floatSeeing = h('div', { class: 'float svc-seeing' }, h('span', { class: 'lbl' }, 'What you’re seeing'), h('div', { class: 'svc-seeing-t' }, ...seeing));
    const legend = isEstate
      ? h('div', { class: 'float r ac g12 svc-legend', role: 'group', 'aria-label': 'Legend' },
        legendItem('Exact', 'svc-key-exact'), legendItem('High', 'svc-key-high'), legendItem('Medium', 'svc-key-medium'), legendItem('Low', 'svc-key-low'),
        legendItem('Shared table', 'svc-key-table'))
      : null;
    return h('div', { class: 'svc-canvas dotbg' }, floatSeeing, shown, legend);
  }

  function legendItem(text, cls) {
    return h('span', { class: 'r ac g8 sm ink2' }, h('svg', { width: 26, height: 8, 'aria-hidden': 'true' }, h('path', { d: 'M0 4h26', class: cls })), text);
  }

  function tablePairs(members) {
    const out = [];
    for (let i = 0; i < members.length; i += 1) for (let j = i + 1; j < members.length; j += 1) out.push([members[i], members[j]]);
    return out;
  }

  function edgeNode(e, pos, currentId) {
    const A = pos[e.a]; const B = pos[e.b];
    const geo = geometry(A, B, e.slot * 16);
    const link = e.link;
    const grade = e.kind === 'pair' ? (['exact', 'high', 'medium'].includes(String(link.confidence).toLowerCase()) ? String(link.confidence).toLowerCase() : 'low') : '';
    const cls = e.kind === 'table' ? 'svc-line svc-line-table' : 'svc-line svc-line-' + grade;
    const sel = !!currentId && currentId === link.id;
    const label = e.kind === 'table' ? 'shares ' + link.table : link.items.length === 1 ? '1 link' : link.items.length + ' links';
    const name = e.kind === 'table'
      ? link.table + ' is shared by ' + link.members.join(', ')
      : link.from + ' to ' + link.to + ': ' + plural(link.items.length, 'link') + ', weakest confidence ' + (link.confidence || 'unknown');
    const w = label.length * 7 + 20;
    return h('svg:a', { href: ctx.href('/services', { ...ctx.query, link: link.id }), class: 'svc-edge' + (sel ? ' on' : ''), aria: { label: name } },
      h('path', { d: geo.d, class: 'svc-hit' }),
      h('path', { d: geo.d, class: cls, 'marker-end': e.kind === 'pair' ? 'url(#svc-mk-' + grade + ')' : undefined }),
      h('rect', { x: geo.mx - w / 2, y: geo.my - 12, width: w, height: 24, rx: 12, class: e.kind === 'table' ? 'svc-pill svc-pill-table' : 'svc-pill' }),
      h('text', { x: geo.mx, y: geo.my + 4, class: e.kind === 'table' ? 'svc-pill-t svc-pill-t-table' : 'svc-pill-t', 'text-anchor': 'middle' }, label));
  }

  function geometry(A, B, off) {
    const dx = B.x - A.x;
    if (Math.abs(dx) > A.w / 2) {
      const right = dx > 0;
      const sx = right ? A.x + A.w : A.x; const ex = right ? B.x : B.x + B.w;
      const sy = A.y + A.h / 2 + off; const ey = B.y + B.h / 2 + off;
      const mid = (sx + ex) / 2;
      return { d: `M${sx} ${sy} C${mid} ${sy} ${mid} ${ey} ${ex} ${ey}`, mx: mid, my: (sy + ey) / 2 };
    }
    const down = B.y > A.y;
    const sx = A.x + A.w / 2 + off; const ex = B.x + B.w / 2 + off;
    const sy = down ? A.y + A.h : A.y; const ey = down ? B.y : B.y + B.h;
    return { d: `M${sx} ${sy} L${ex} ${ey}`, mx: (sx + ex) / 2, my: (sy + ey) / 2 };
  }

  function nodeNode(n, p, lit, isEstate) {
    const sub = isEstate
      ? [n.out ? plural(n.out, 'call') + ' out' : null, n.in ? plural(n.in, 'call') + ' in' : null].filter(Boolean).join(' · ') || 'No call links'
      : plural(n.routes, 'route');
    const sub2 = isEstate ? (n.tables.length ? 'Shares ' + n.tables.join(', ') : '') : n.withHandler < n.routes ? number(n.routes - n.withHandler) + ' without a handler' : '';
    const body = h('g', { class: 'svc-node' + (lit ? ' on' : '') },
      h('rect', { x: p.x, y: p.y, width: p.w, height: p.h, rx: 12, class: 'svc-box' }),
      h('text', { x: p.x + 16, y: p.y + 28, class: 'svc-name' }, clip(n.name, 22)),
      h('text', { x: p.x + 16, y: p.y + 48, class: 'svc-sub' }, clip(sub, 26)),
      sub2 ? h('text', { x: p.x + 16, y: p.y + 68, class: 'svc-sub2' }, clip(sub2, 28)) : null,
      h('svg:title', null, n.name + ' · ' + sub + (sub2 ? ' · ' + sub2 : '')));
    // In this workspace's own map a service is a folder of this index, so it opens on the graph.
    return isEstate ? body : h('svg:a', { href: ctx.href('/graph', { lens: 'folders', focus: n.folder }), class: 'svc-nodelink', aria: { label: n.name + ', ' + sub + '. Show on graph' } }, body);
  }

  function clip(s, n) { return s.length > n ? s.slice(0, n - 1) + '…' : s; }

  // ---- inspector --------------------------------------------------------------------------------

  function linkTitle(l) { return l.table ? l.table + ' shared' : l.from + ' → ' + l.to; }

  function inspector(isEstate, d, links, current) {
    if (!isEstate) {
      return h('aside', { class: 'svc-side c', 'aria-label': 'Selected link' },
        h('div', { class: 'pad c g8 svc-sec' }, EmptyState({
          caption: 'No estate', icon: 'services', title: 'No estate is configured',
          text: 'To see how services call each other, name the repositories of your system in an estate file and point GraphLume at it.',
        })),
        h('div', { class: 'pad c g8 svc-sec' },
          h('span', { class: 'lbl' }, 'How to set one up'),
          h('p', { class: 'sub sm' }, 'Write graphlume.system.yml next to .graphlume.yml, one member per repository with its own index, then add estate: graphlume.system.yml to .graphlume.yml and restart this server.'),
          CodeBlock({ label: 'Estate file example', lines: EXAMPLE.map((t, i) => ({ n: i + 1, spans: t })) })),
        d.notes.length ? h('div', { class: 'pad c g8 svc-sec' }, h('span', { class: 'lbl' }, 'What the routes say'), ...d.notes.map((n) => h('p', { class: 'sub sm' }, n))) : null);
    }
    if (!current) {
      return h('aside', { class: 'svc-side c', 'aria-label': 'Selected link' },
        h('div', { class: 'pad c g8 svc-sec' }, EmptyState({ caption: 'Nothing joined', icon: 'services', title: 'No links between these services',
          text: 'The estate was read, but no call or shared table crosses between its members. This is a lower bound: calls assembled at run time are not seen.' })),
        freshness(d), notesBlock(d));
    }
    return h('aside', { class: 'svc-side c', 'aria-label': 'Selected link' },
      head(current), evidence(current), actions(current), allLinks(links, current), freshness(d), notesBlock(d));
  }

  function head(l) {
    if (l.table) {
      return h('div', { class: 'pad c g8 svc-sec' },
        h('div', { class: 'r ac g8' }, Chip({ class: 'svc-chip-table', label: 'Shared table' }), h('span', { class: 'lbl' }, 'Selected')),
        h('span', { class: 'b svc-title' }, l.table + ' ← ' + l.members.join(' · ')),
        h('p', { class: 'svc-para' }, l.members.length + ' services touch ', h('span', { class: 'mono b' }, l.table), '. ', l.writers.length ? 'Written by ' + l.writers.join(', ') + '. ' : '', l.readers.length ? 'Read by ' + l.readers.join(', ') + '.' : ''));
    }
    const weak = gradeRank(l.confidence) < 3;
    const parts = [];
    if (l.http) parts.push(plural(l.http, 'HTTP call') + ' that ' + l.to + ' answers');
    if (l.go) parts.push(plural(l.go, 'Go call') + ' into code that ' + l.to + ' defines');
    return h('div', { class: 'pad c g8 svc-sec' },
      h('div', { class: 'r ac g8' }, Chip({ tone: weak ? 'warn' : 'ok', label: weak ? 'Weak match' : 'Matches' }), h('span', { class: 'lbl' }, 'Selected')),
      h('span', { class: 'b svc-title' }, l.from + ' → ' + l.to),
      h('p', { class: 'svc-para' }, l.from + ' makes ' + parts.join(' and ') + '.'));
  }

  function evidence(l) {
    if (l.table) {
      return h('div', { class: 'pad c g8 svc-sec' }, h('span', { class: 'lbl' }, 'Evidence'),
        h('p', { class: 'sub sm' }, l.why), h('span', { class: 'sub sm' }, 'Tables are matched by name alone. ', ConfidenceBadge({ grade: l.confidence })));
    }
    const rows = showAll ? l.items : l.items.slice(0, SHOWN_EVIDENCE);
    return h('div', { class: 'pad c g8 svc-sec' },
      h('span', { class: 'lbl' }, 'Evidence'),
      ...rows.map((i) => h('div', { class: 'c g4 svc-ev' },
        h('div', { class: 'r ac jb g8' }, h('span', { class: 'mono b ell' }, i.kind === 'http_link' ? i.method + ' ' + i.route : i.caller + ' → ' + i.callee), ConfidenceBadge({ grade: i.confidence })),
        h('div', { class: 'r ac jb g8' }, h('span', { class: 'sub' }, 'The call'), h('span', { class: 'mono sm' }, i.callAt || '–')),
        i.kind === 'http_link' ? h('div', { class: 'r ac jb g8' }, h('span', { class: 'sub' }, 'The route'), h('span', { class: 'mono sm' }, i.routeAt || '–')) : null)),
      l.items.length > SHOWN_EVIDENCE
        ? h('div', { class: 'r ac jb' }, h('span', { class: 'sub sm' }, 'Showing ' + number(rows.length) + ' of ' + number(l.items.length)),
          Button({ label: showAll ? 'Show fewer' : 'Show all', size: 'sm', onClick: () => { showAll = !showAll; draw(); } }))
        : null,
      l.http ? h('span', { class: 'sub sm' }, 'Match is by method and path. Paths are in the member’s own repository.') : null);
  }

  function actions(l) {
    const symbol = l.table ? '' : (l.items[0] && l.items[0].caller) || '';
    const q = symbol ? { symbol } : {};
    return h('div', { class: 'pad c g8 svc-sec' },
      h('span', { class: 'lbl' }, 'Explore this link'),
      h('div', { class: 'r g8 w' },
        Button({ label: 'Build context pack', variant: 'primary', size: 'sm', href: ctx.href('/pack', q) }),
        Button({ label: 'Show on graph', size: 'sm', href: ctx.href('/graph', symbol ? { sel: symbol } : {}) })));
  }

  function allLinks(links, current) {
    return h('div', { class: 'c svc-sec svc-all' },
      h('h2', { class: 'lbl svc-all-h' }, 'All links'),
      ...links.map((l) => Row({
        dense: true, href: ctx.href('/services', { ...ctx.query, link: l.id }), selected: current && l.id === current.id,
        title: l.table ? l.table : l.from + ' → ' + l.to,
        trailing: l.table ? [h('span', { class: 'sub sm nw' }, 'Shared by ' + l.members.length)] : [h('span', { class: 'sub sm nw' }, plural(l.items.length, 'link')), ConfidenceBadge({ grade: l.confidence })],
      })));
  }

  function freshness(d) {
    const byMember = new Map();
    d.notes.map(memberNote).filter(Boolean).forEach((n) => byMember.set(n.member, n.text));
    // Members that carry the very same note are listed together once.
    const groups = new Map();
    for (const n of d.nodes) { const t = byMember.get(n.name) || ''; if (!groups.has(t)) groups.set(t, []); groups.get(t).push(n.name); }
    const rows = [...groups.entries()].map(([text, names]) => h('div', { class: 'c g4' },
      h('span', { class: 'r ac g8' }, h('span', { class: 'dot ' + (text ? 'warn' : ''), 'aria-hidden': 'true' }), names.join(', ')),
      text ? h('span', { class: 'sub sm' }, text) : null));
    return h('div', { class: 'pad c g8 svc-sec' },
      h('span', { class: 'lbl' }, 'Index freshness'),
      ...(rows.length ? rows : [h('span', { class: 'sub sm' }, 'No members to report on.')]),
      h('span', { class: 'sub sm' }, byMember.size ? 'Notes are the estate’s own. Per-member index ages are not reported.' : 'The estate reported no note about any member’s index. Per-member index ages are not reported.'));
  }

  function notesBlock(d) {
    const rest = d.notes.filter((n) => !memberNote(n));
    if (!rest.length && !d.summary && !d.page) return null;
    return h('div', { class: 'pad c g8 svc-sec' },
      h('span', { class: 'lbl' }, 'What this map cannot see'),
      d.summary ? h('p', { class: 'sub sm' }, d.summary) : null,
      d.page && d.page.total > d.page.returned + d.page.offset ? h('p', { class: 'sub sm' }, 'Showing ' + number(d.page.returned + d.page.offset) + ' of ' + number(d.page.total) + ' links.') : null,
      ...rest.map((n) => h('p', { class: 'sub sm' }, n)));
  }
}
