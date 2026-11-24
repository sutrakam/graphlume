// The inspector on the right: what is selected, in one sentence, with its numbers, its evidence and where to go next.
// Builders take plain models (index.js fills them from tool answers) and return DOM. Nothing here is fetched.
import { h } from '../../core/h.js';
import { icon } from '../../core/icons.js';
import { breakPath, number, plural } from '../../core/format.js';
import { Chip, ConfidenceBadge, Kind, SkeletonLines } from '../../components/index.js';
import { languageBadge, riskWord } from './parse.js';

const RISK_TONE = { low: 'ok', moderate: 'warn', medium: 'warn', high: 'crit', unknown: 'default' };

export function RiskChip(level, atLeast) {
  const word = riskWord(level) + (atLeast ? ' or higher' : '');
  return Chip({ label: word, tone: RISK_TONE[String(level).toLowerCase()] || 'default' });
}

const sentence = (...parts) => h('p', { class: 'gx-sentence' }, ...parts);
const b = (t) => h('b', null, t);

/** One of the numbers under the sentence. `null` shows an en dash, never a guess. */
function Fig(value, label) {
  return h('div', { class: 'c' }, h('span', { class: 'med' }, value === null || value === undefined ? '–' : number(value)), h('span', { class: 'sub sm' }, label));
}

/** A path that wraps after its slashes only: each folder name stays in one piece. */
function PathText(path) {
  const parts = breakPath(path);
  const out = [];
  parts.forEach((p, i) => { out.push(h('span', { class: 'gx-seg' }, p)); if (i < parts.length - 1) out.push(document.createElement('wbr')); });
  return out;
}

function Head({ badge, word, name, sub, actions }) {
  return h('div', { class: 'pad c g12 gx-sec' },
    h('div', { class: 'r ac g8' }, badge, h('span', { class: 'lbl' }, `Selected ${word}`)),
    h('div', { class: 'c g4' }, h('span', { class: 'mono b gx-title', title: name }, name), sub ? h('span', { class: 'mono mut gx-path', title: sub }, ...PathText(sub)) : null),
    actions && actions.length ? h('div', { class: 'r g8 w' }, actions) : null);
}

function ExploreRow({ label, href, sub, onClick }) {
  const kids = [h('span', { class: 'f1' }, label), sub ? h('span', { class: 'sub sm gx-ex-sub' }, sub) : null, icon('chevronRight', { size: 's' })];
  return onClick
    ? h('button', { class: 'row-i gx-ex', type: 'button', on: { click: onClick } }, ...kids)
    : h('a', { class: 'row-i gx-ex', href }, ...kids);
}

function Explore(rows) {
  return h('div', { class: 'pad c gx-explore' }, h('span', { class: 'lbl gx-explore-h' }, 'Keep exploring'), rows.map(ExploreRow));
}

/** "What we couldn't see": the answer's own words about what it left out. */
function Unseen({ state, lead, more }) {
  if (state === 'loading') return h('div', { class: 'pad' }, SkeletonLines({ widths: ['100%', '70%'], label: 'Checking what could not be seen' }));
  if (!lead && !(more && more.length)) {
    return h('div', { class: 'pad' }, h('div', { class: 'banner ok' }, icon('check', { size: 's' }), h('span', { class: 'banner-body' }, b('What we couldn’t see. '), 'Nothing is flagged for this selection.')));
  }
  return h('div', { class: 'pad' }, h('div', { class: 'banner' }, icon('alert', { size: 's' }),
    h('span', { class: 'banner-body' }, b('What we couldn’t see. '), lead || more[0],
      lead && more && more.length ? h('details', { class: 'gx-more-d' }, h('summary', null, `${number(more.length)} more`), more.map((m) => h('p', { class: 'gx-more-p' }, m))) : null)));
}

const TIER_SENTENCE = {
  exact: 'A compiler resolved this call, so it is not a guess.',
  high: 'A strong match on names and imports. Rarely wrong.',
  medium: 'Likely, but not proved. Worth a quick look.',
  low: 'A name match only. Verify it before relying on it.',
};

/** The selected link with its evidence. `link` = { from, to, tier, why, count, evidence: { path, line, label, href } } */
function LinkSection(link) {
  if (!link) {
    return h('div', { class: 'pad c g8 gx-sec' }, h('span', { class: 'lbl' }, 'Selected link'), h('span', { class: 'sub sm' }, 'Click a line or a box to see how the two ends are linked and what proves it.'));
  }
  return h('div', { class: 'pad c g8 gx-sec' },
    h('span', { class: 'lbl' }, 'Selected link'),
    h('div', { class: 'r ac jb g8' }, h('span', { class: 'mono gx-link-t', title: `${link.from} → ${link.to}` }, `${link.from} → ${link.to}`), link.tier ? ConfidenceBadge({ grade: link.tier }) : null),
    h('span', { class: 'sub sm' }, link.tier ? TIER_SENTENCE[link.tier] + ' ' : '',
      link.evidence ? ['Evidence: ', h('a', { class: 'lnk mono', href: link.evidence.href, title: link.evidence.path + ':' + link.evidence.line }, link.evidence.label)] : null,
      link.count > 1 ? ` The call is written in ${number(link.count)} places.` : ''),
    link.why ? h('span', { class: 'sub sm gx-why' }, 'How it was found: ' + link.why) : null);
}

/** A function or a test. See the model in index.js. */
export function fnInspector(m) {
  const s = m.summary;
  let summary;
  if (s.state === 'loading') summary = SkeletonLines({ widths: ['100%', '84%', '40%'], label: 'Loading what depends on this' });
  else if (s.state === 'unavailable') summary = sentence('We could not work out what depends on this one.');
  else {
    const more = s.atLeast ? 'at least ' : '';
    summary = sentence(
      'Changing this affects ', b(`${more}${plural(s.direct, 'function')} directly`), ' and ', b(`${more}${number(s.indirect)} more indirectly`), '. ',
      s.tests !== null && s.tests !== undefined ? [b(plural(s.tests, 'test')), s.tests === 1 ? ' covers it. ' : ' cover it. '] : null,
      'Overall risk is ', RiskChip(s.riskLevel, s.riskAtLeast), '.');
  }
  const owners = m.owners;
  const rows = [
    { label: m.stats.callers === null ? 'All callers' : m.stats.callers === 0 ? 'Who calls it (none recorded)' : `All ${plural(m.stats.callers, 'caller')}`, href: m.hrefs.callers },
    { label: 'Tables it can reach', href: m.hrefs.tables },
    { label: s.tests === null || s.tests === undefined ? 'Tests that cover it' : `${plural(s.tests, 'test')} that cover it`, href: m.hrefs.tests },
    { label: 'Plan a safe change', href: m.hrefs.plan },
    { label: 'Who owns it', href: m.hrefs.owners, sub: owners && owners.state === 'ready' && owners.people.length ? owners.people.slice(0, 2).join(', ') : '' },
  ];
  const sec = [
    Head({
      badge: Kind({ kind: m.badge }), word: m.word, name: m.name, sub: m.sub,
      actions: [
        h('a', { class: 'btn pri sm', href: m.hrefs.open }, 'Open full page'),
        h('a', { class: 'btn sm', href: m.hrefs.pack }, 'Build context pack'),
        m.follow ? h('button', { class: 'btn sm', type: 'button', on: { click: m.follow.onClick } }, m.follow.label) : null,
      ],
    }),
    h('div', { class: 'pad c g12 gx-sec' }, summary,
      h('div', { class: 'r g16' }, Fig(m.stats.callers, 'Callers'), Fig(m.stats.calls, 'Calls'), Fig(m.stats.tests, 'Tests'))),
    LinkSection(m.link),
    Explore(rows),
    Unseen(m.unseen),
  ];
  return h('div', { class: 'gx-insp' }, ...sec);
}

/** Several definitions share the name: ask which one. */
export function candidatesInspector(m) {
  return h('div', { class: 'gx-insp' },
    Head({ badge: Kind({ kind: 'fn' }), word: 'function', name: m.name, sub: `${number(m.candidates.length)} definitions share this name`, actions: [] }),
    h('div', { class: 'pad c g8' }, h('span', { class: 'lbl' }, 'Which one?'),
      m.candidates.map((c) => h('a', { class: 'row-i gx-cand', href: c.href }, h('span', { class: 'c f1 gx-cand-t' }, h('span', { class: 'mono b ell' }, c.label), h('span', { class: 'sub sm ell', title: c.path }, c.sub)), icon('chevronRight', { size: 's' })))));
}

/** A folder. `m.data` is a folder row of the structure answer. */
export function folderInspector(m) {
  const f = m.data;
  const rows = [
    { label: `Go inside ${f.name}`, href: m.hrefs.inside },
    { label: 'See it in the folder list', href: m.hrefs.list },
    { label: 'Plan a safe change', href: m.hrefs.plan },
    { label: 'Who owns it', href: m.hrefs.owners, sub: f.owners && f.owners.length ? f.owners.slice(0, 2).join(', ') : '' },
  ];
  const where = [f.self ? 'The files directly in this folder' : f.kind === 'module' ? [f.lang, 'module'].filter(Boolean).join(' ') : [f.lang, 'folder'].filter(Boolean).join(' '), `${number(f.files)} files`].join(' · ');
  return h('div', { class: 'gx-insp' },
    Head({
      badge: Kind({ kind: languageBadge(f.language) || 'pk', label: languageBadge(f.language) ? undefined : 'dir' }), word: f.self ? 'files' : 'folder', name: f.path, sub: where,
      actions: [h('a', { class: 'btn pri sm', href: m.hrefs.open }, 'Open full page'), h('a', { class: 'btn sm', href: m.hrefs.pack }, 'Build context pack')],
    }),
    h('div', { class: 'pad c g12 gx-sec' },
      sentence('This folder holds ', b(plural(f.symbols, 'symbol')), '. ',
        m.relations ? ['It calls ', b(plural(m.relations.out, 'other folder')), ' here and ', b(plural(m.relations.in, 'folder')), m.relations.in === 1 ? ' here depends on it. ' : ' here depend on it. '] : null,
        'Overall risk is ', RiskChip(f.risk), '.',
        f.testedPct !== null ? [' About ', b(`${Math.round(f.testedPct)}%`), ' of it is reached by a test.'] : null),
      h('div', { class: 'r g16' }, Fig(f.files, 'Files'), Fig(f.callsOut, 'Calls out'), Fig(f.callsIn, 'Used by'))),
    LinkSection(m.link),
    m.hot && m.hot.length ? h('div', { class: 'pad c g8 gx-sec' }, h('span', { class: 'lbl' }, 'Most-changed files here'),
      m.hot.map((x) => h('div', { class: 'r ac jb g8' }, h('span', { class: 'mono gx-hot', title: x.path }, x.name), h('span', { class: 'sub sm nw' }, x.when)))) : null,
    Explore(rows),
    Unseen({ state: 'ready', lead: m.unseen && m.unseen.lead, more: m.unseen && m.unseen.more }));
}

/** A folder outside the one being looked at: all we know is how it is linked to the folders here. */
export function outsideInspector(m) {
  const o = m.data;
  return h('div', { class: 'gx-insp' },
    Head({
      badge: Kind({ kind: 'pk', label: 'dir' }), word: 'folder', name: o.path, sub: `Outside ${m.scope}`,
      actions: [h('a', { class: 'btn pri sm', href: m.hrefs.inside }, 'Go inside'), h('a', { class: 'btn sm', href: m.hrefs.open }, 'Open full page')],
    }),
    h('div', { class: 'pad c g12 gx-sec' },
      sentence(b(o.path), ' is not inside ', b(m.scope), '. It makes ', b(plural(o.callsOut, 'call')), ' into the folders here, and they make ', b(plural(o.callsIn, 'call')), ' into it.'),
      h('div', { class: 'r g16' }, Fig(o.callsOut, 'Calls in'), Fig(o.callsIn, 'Calls out'))),
    Explore(m.explore),
    h('div', { class: 'pad' }, h('div', { class: 'banner info' }, icon('alert', { size: 's' }), h('span', { class: 'banner-body' }, b('What we couldn’t see. '), 'This folder is outside the view, so its own size and risk are not shown. Go inside it to see them.'))));
}

/** A link between two folders (or the cells of the matrix). `m.data` = { from, to, calls, exact, high, medium, low } */
export function folderLinkInspector(m) {
  const e = m.data;
  const tiers = ['exact', 'high', 'medium', 'low'].filter((t) => e[t] > 0);
  return h('div', { class: 'gx-insp' },
    Head({
      badge: Kind({ kind: 'pk', label: '→' }), word: 'link', name: `${m.fromName} → ${m.toName}`, sub: `${plural(e.calls, 'call')}`,
      actions: m.hrefs.from ? [h('a', { class: 'btn pri sm', href: m.hrefs.from }, `Go inside ${m.fromName}`), m.hrefs.to ? h('a', { class: 'btn sm', href: m.hrefs.to }, `Go inside ${m.toName}`) : null] : [],
    }),
    h('div', { class: 'pad c g12 gx-sec' },
      sentence(b(m.fromName), ' calls ', b(m.toName), ' ', b(plural(e.calls, 'time')), '. ', e.exact === e.calls ? 'Every call is proved by a compiler.' : `${number(e.exact)} of them are proved by a compiler.`),
      h('div', { class: 'r g16' }, Fig(e.exact, 'Exact'), Fig(e.high, 'High'), Fig(e.medium, 'Medium'), Fig(e.low, 'Low'))),
    h('div', { class: 'pad c g8 gx-sec' }, h('span', { class: 'lbl' }, 'How sure'),
      h('div', { class: 'r g8 w' }, tiers.map((t) => h('span', { class: 'r ac g4' }, ConfidenceBadge({ grade: t }), h('span', { class: 'sub sm tnum' }, number(e[t])))))),
    h('div', { class: 'pad c' }, h('span', { class: 'lbl gx-explore-h' }, 'Keep exploring'),
      m.explore.map(ExploreRow)));
}

/** A hop of a trace (a link between two functions with its evidence). */
export function hopInspector(m) {
  return h('div', { class: 'gx-insp' },
    Head({
      badge: Kind({ kind: 'fn' }), word: 'link', name: `${m.from} → ${m.to}`, sub: m.evidence ? m.evidence.path + ':' + m.evidence.line : '',
      actions: [h('a', { class: 'btn pri sm', href: m.hrefs.from }, `Open ${m.from}`), h('a', { class: 'btn sm', href: m.hrefs.to }, `Open ${m.to}`)],
    }),
    LinkSection(m.link),
    h('div', { class: 'pad c' }, h('span', { class: 'lbl gx-explore-h' }, 'Keep exploring'), m.explore.map(ExploreRow)),
    Unseen(m.unseen));
}

/** Nothing selected in a lens that has no default. */
export function scopeInspector(m) {
  return h('div', { class: 'gx-insp' },
    Head({
      badge: Kind({ kind: 'pk', label: 'dir' }), word: 'scope', name: m.name, sub: m.sub,
      actions: [h('a', { class: 'btn pri sm', href: m.hrefs.open }, 'Open folder list'), h('a', { class: 'btn sm', href: m.hrefs.pack }, 'Build context pack')],
    }),
    h('div', { class: 'pad c g12 gx-sec' }, sentence(...m.sentence), h('div', { class: 'r g16' }, m.figs.map(([v, l]) => Fig(v, l)))),
    h('div', { class: 'pad c g8 gx-sec' }, h('span', { class: 'lbl' }, 'Selected link'), h('span', { class: 'sub sm' }, 'Click a box to see its details, or a line to see how two folders are linked.')),
    Explore(m.explore),
    h('div', { class: 'pad' }, h('div', { class: 'banner info' }, icon('alert', { size: 's' }), h('span', { class: 'banner-body' }, b('What we couldn’t see. '), m.unseen))));
}

/** The inspector while nothing can be shown (loading, not available). */
export function quietInspector(text) {
  return h('div', { class: 'gx-insp' }, h('div', { class: 'pad c g8' }, h('span', { class: 'lbl' }, 'Details'), h('span', { class: 'sub' }, text)));
}
