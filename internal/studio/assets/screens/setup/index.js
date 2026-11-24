// First-run setup (#/setup/<step>): five steps with the languages GraphLume really found. Languages, files and the tools that
// proved their links come from `graph` (run_language_stats, edges), `coverage` and `overview`. The wizard does not install or
// build anything yet: controls that would are drawn only when the server has writes on, and are inert in this milestone.
import { h, mount } from '../../core/h.js';
import { loadCss } from '../../core/css.js';
import { icon } from '../../core/icons.js';
import { number, plural, percent, relativeTime } from '../../core/format.js';
import { ToolNotRegisteredError } from '../../core/api.js';
import { Card } from '../../components/card.js';
import { Button } from '../../components/button.js';
import { Chip } from '../../components/chip.js';
import { Toggle } from '../../components/toggle.js';
import { Meter } from '../../components/meter.js';
import { EmptyState, NotAvailable } from '../../components/empty-state.js';
import { ConfidenceBadge } from '../../components/confidence-badge.js';
import { toolCaller, fill, box, loadLanguages } from '../overview/kit.js';
import { parseOverview, builtAt, indexState } from '../overview/parse.js';
import { parseCoverage, shareText, shortShare } from '../settings/parse.js';

export const title = 'First-run setup';

/** Two letters for the language badge: the whole name when it is short, the capitals of a camel-case name, else the first two letters. */
const badge = (name) => (name.length <= 3 ? name : (name.match(/[A-Z]/g) || []).slice(0, 2).join('') || name.slice(0, 2));

export const STEPS = [
  { id: 'languages', name: 'Find your languages' },
  { id: 'tools', name: 'Choose your tools' },
  { id: 'index', name: 'Build the index' },
  { id: 'agents', name: 'Connect your agents' },
  { id: 'check', name: 'Check it works' },
];

const HEADINGS = {
  languages: 'Here is what is in your project',
  tools: 'Choose the tools that make answers exact',
  index: 'Build the index',
  agents: 'Connect your agents',
  check: 'Check that it works',
};

/** @param {ScreenContext} ctx */
export default async function setup(ctx) {
  await loadCss(new URL('./setup.css', import.meta.url));
  const known = STEPS.findIndex((s) => s.id === ctx.params.step);
  if (ctx.params.step && known < 0) ctx.navigate('/setup/languages', undefined, { replace: true });
  const n = Math.max(0, known);
  const step = STEPS[n];
  const call = toolCaller(ctx);
  const has = (t) => ctx.hasTool(t);
  const settle = (p) => p.then((value) => ({ ok: true, value }), (error) => ({ ok: false, error }));
  const to = (i) => ctx.href('/setup/' + STEPS[i].id);

  // the shell (Rail, top bar) is hidden while the wizard is open, as on the board
  document.documentElement.classList.add('studio-setup');

  const languages = () => loadLanguages(call, has);

  const body = box('c g12 su-body');
  const sub = h('p', { class: 'sub su-sub' }, '');
  const foot = box('r ac jb card pad su-foot');

  const nav = (...btns) => box('r g8', btns);
  const back = () => (n > 0 ? Button({ label: 'Back', href: to(n - 1) }) : null);
  const setFoot = (summary, detail, ...actions) => mount(foot, box('c', h('span', { class: 'b' }, summary), detail ? h('span', { class: 'sub' }, detail) : null), nav(back(), ...actions));

  const noIndex = () => EmptyState({ icon: 'logo', title: 'No index yet', text: 'Build one with “graphlume index” in this project, then come back.', headingLevel: 2 });

  /** The badge of a language: Exact only when a compiler read all of it; a measured share when it read part. */
  const tierBadge = (r) => (r.tier === 'compiler' ? ConfidenceBadge({ grade: 'exact' })
    : r.tier === 'partial' ? Chip({ label: 'Compiler-checked · ' + (shortShare(r) || 'part'), tone: 'warn', title: 'A compiler read ' + shareText(r) + '. The rest is read from the code and graded link by link.' })
      : null);
  const wanted = String(ctx.query && ctx.query.lang ? ctx.query.lang : '').toLowerCase();
  const card = (r, ...kids) => {
    const c = Card({ class: 'r ac g16 pad' + (wanted && String(r.id).toLowerCase() === wanted ? ' su-on' : ''), label: r.name }, ...kids);
    if (wanted && String(r.id).toLowerCase() === wanted) {
      c.setAttribute('tabindex', '-1');
      c.setAttribute('aria-current', 'true');
      requestAnimationFrame(() => { if (c.isConnected) { c.scrollIntoView({ block: 'center' }); c.focus({ preventScroll: true }); } });
    }
    return c;
  };

  if (step.id === 'languages') {
    setFoot('Nothing leaves this computer', 'Indexing runs locally.', Button({ label: 'Continue to choose your tools', variant: 'primary', href: to(1) }));
    fill(body, {
      job: languages,
      render: (rows) => {
        if (!rows.length) return noIndex();
        mount(sub, 'We found ' + plural(rows.length, 'language') + '. GraphLume reads each one with the best tool it has: a compiler where it can, its own parser otherwise.');
        return rows.map((r) => card(r,
          h('span', { class: 'ico-b acc su-ico' }, badge(r.name)),
          box('c f1', h('span', { class: 'b su-lang' }, r.name, ' ', h('span', { class: 'mut su-light' }, '· ' + plural(r.files, 'file'))),
            h('span', { class: 'sub' }, number(r.definitions) + (r.definitions === 1 ? ' definition' : ' definitions') + ' found.')),
          tierBadge(r)));
      },
      notAvailable: { enabledBy: 'Turns on when the server registers the graph or coverage tool.' },
    });
  } else if (step.id === 'tools') {
    fill(body, {
      job: languages,
      render: (rows) => {
        if (!rows.length) { setFoot('No languages to set up', null, Button({ label: 'Continue to build the index', variant: 'primary', href: to(2) })); return noIndex(); }
        const full = rows.filter((r) => r.tier === 'compiler').length;
        const part = rows.filter((r) => r.tier === 'partial').length;
        mount(sub, 'We found ' + plural(rows.length, 'language') + '. A compiler tool lets GraphLume prove which function a call really reaches, instead of guessing from names. Nothing is installed without your OK.');
        setFoot(full + ' of ' + rows.length + ' languages are fully checked by a compiler' + (part ? ', ' + part + ' partly' : ''), 'No tools that run your build are turned on.', Button({ label: 'Continue to build the index', variant: 'primary', href: to(2) }));
        const how = (r) => (r.tier === 'compiler' ? 'Proved by ' + (r.tools.join(', ') || 'a compiler') + ' in every file. Nothing to install.'
          : r.tier === 'partial' ? (r.tools.join(', ') || 'A compiler') + ' read ' + shareText(r) + '. The rest is read from the code and graded by how sure each link is.'
            : r.tier === 'unknown' ? 'Whether a compiler read this language could not be counted.'
              : 'No compiler tool ran for this language, so its links are read from the code and graded by how sure each link is.');
        const status = (r) => (r.tier === 'compiler' ? Chip({ label: 'Ready', tone: 'ok' })
          : r.tier === 'partial' ? Chip({ label: 'Partly checked · ' + shortShare(r), tone: 'warn' })
            : r.tier === 'unknown' ? Chip({ label: 'Not known' })
              : (ctx.writes ? Toggle({ label: 'Set up a compiler tool for ' + r.name }) : Chip({ label: 'Parsed only' })));
        return rows.map((r) => card(r,
          h('span', { class: 'ico-b su-ico ' + (r.tier === 'compiler' ? 'ok' : 'warn') }, r.tier === 'compiler' ? icon('check') : badge(r.name)),
          box('c f1', h('span', { class: 'b su-lang' }, r.name, ' ', h('span', { class: 'mut su-light' }, '· ' + plural(r.files, 'file'))),
            h('span', { class: 'sub' }, how(r))),
          r.tier === 'compiler' ? ConfidenceBadge({ grade: 'exact' }) : null,
          status(r)));
      },
      notAvailable: { enabledBy: 'Turns on when the server registers the graph or coverage tool.' },
    });
    setFoot('Reading the languages…', null);
  } else if (step.id === 'index') {
    setFoot('Your index is the one this server reads', null, Button({ label: 'Continue to connect your agents', variant: 'primary', href: to(3) }));
    fill(body, {
      job: async () => parseOverview(await call('overview')),
      render: (o) => {
        if (!o.ok) return noIndex();
        const when = builtAt(o);
        mount(sub, 'The index is what lets GraphLume answer questions about your code. This one is already built.');
        return Card({ class: 'c g12 pad', label: 'The index' },
          box('r ac jb', h('span', { class: 'b' }, o.project), Chip({ label: indexState(o) === 'live' ? 'Up to date' : indexState(o) === 'stale' ? 'Out of date' : 'Status unknown', tone: indexState(o) === 'live' ? 'ok' : indexState(o) === 'stale' ? 'warn' : '' })),
          Meter({ value: 100, tone: 'ok', size: 'lg', label: 'Index built' }),
          h('span', { class: 'sub' }, number(o.symbols) + ' symbols in ' + plural(o.files, 'file') + ' and ' + plural(o.relationships, 'link') + (when ? ', built ' + relativeTime(when) : '') + '.'),
          ctx.writes ? Button({ label: 'Rebuild the index', size: 'sm', class: 'su-fit' }) : h('span', { class: 'sub' }, 'To rebuild it, run “graphlume index” in the project folder.'));
      },
      notAvailable: { enabledBy: 'Turns on when the server registers the overview tool.' },
    });
  } else if (step.id === 'agents') {
    setFoot('Agents are optional', 'You can connect them later from Agent activity.', Button({ label: 'Continue to check it works', variant: 'primary', href: to(4) }));
    body.append(Card({ class: 'pad' }, NotAvailable({ feature: 'Agent connections', enabledBy: 'Turns on when the server can read and write agent connections.' })),
      h('a', { class: 'lnk', href: ctx.href('/agents') }, 'Open agent activity'));
  } else {
    setFoot('Nothing here changes your code', null, Button({ label: 'Open the overview', variant: 'primary', href: ctx.href('/') }));
    fill(body, {
      job: async () => {
        const [ov, cov] = await Promise.all([has('overview') ? settle(call('overview')) : null, has('coverage') ? settle(call('coverage')) : null]);
        if (!ov && !cov) throw new ToolNotRegisteredError('This tool is not registered on this server.', { tool: 'overview', status: 404 });
        const checks = [];
        if (ov) { const o = ov.ok ? parseOverview(ov.value) : null; checks.push({ ok: !!(o && o.ok), title: 'The index can be read', detail: o && o.ok ? number(o.symbols) + ' symbols in ' + plural(o.files, 'file') + '.' : 'The overview tool did not answer.' }); }
        if (cov) { const c = cov.ok ? parseCoverage(cov.value) : null; checks.push({ ok: !!(c && c.ok), title: 'Links between code are resolved', detail: c && c.pct !== undefined ? percent(c.pct) + ' of ' + number(c.named) + ' references were bound to a definition' + (c.byCompiler ? ', ' + number(c.byCompiler) + ' proved by a compiler.' : '.') : 'The coverage tool did not answer.' }); }
        return checks;
      },
      render: (checks) => {
        const allOk = checks.every((c) => c.ok);
        mount(sub, allOk ? 'Everything GraphLume checked is working.' : 'Some checks did not pass. The details say which.');
        return checks.map((c) => Card({ class: 'r ac g16 pad', label: c.title },
          h('span', { class: 'ico-b su-ico ' + (c.ok ? 'ok' : 'crit') }, icon(c.ok ? 'check' : 'alert')),
          box('c f1', h('span', { class: 'b su-lang' }, c.title), h('span', { class: 'sub' }, c.detail)),
          Chip({ label: c.ok ? 'Passed' : 'Failed', tone: c.ok ? 'ok' : 'crit' })));
      },
      notAvailable: { enabledBy: 'Turns on when the server registers the overview or coverage tool.' },
    });
  }

  const aside = h('aside', { class: 'su-aside', aria: { label: 'Setup progress' } },
    box('r ac g12', h('span', { class: 'su-logo' }, icon('logo')), h('span', { class: 'su-brand' }, 'GraphLume')),
    box('c g4', h('span', { class: 'su-lead' }, 'Set up your project in five short steps'), h('span', { class: 'su-lead-sub' }, 'About two minutes. You can change any choice later.')),
    h('ol', { class: 'su-steps' }, STEPS.map((s, i) => h('li', null,
      h('a', { class: 'su-step' + (i === n ? ' on' : ''), href: to(i), aria: { current: i === n ? 'step' : undefined } },
        h('span', { class: 'su-num' + (i < n ? ' done' : i === n ? ' now' : '') }, i < n ? icon('check', { size: 's' }) : String(i + 1)),
        h('span', null, s.name, i < n ? h('span', { class: 'sr-only' }, ' (done)') : null))))),
    box('c g8 su-priv', h('span', { class: 'r ac g8 b' }, icon('rules', { size: 's' }), 'Your code stays on this computer'), h('span', { class: 'su-priv-sub' }, 'Indexing runs locally. Nothing is uploaded.')));

  // not a <main>: the shell's <main id="main"> already holds this screen, and a page has one main landmark
  const main = h('div', { class: 'su-main' },
    box('c g24 su-col',
      box('c g8 su-head', h('span', { class: 'lbl' }, 'Step ' + (n + 1) + ' of ' + STEPS.length), h('h1', { class: 'h1 su-h1' }, HEADINGS[step.id]), sub),
      body, foot));
  const el = h('div', { class: 'su-root' }, aside, main);
  return { el, title: step.name + ' · First-run setup', destroy() { document.documentElement.classList.remove('studio-setup'); } };
}
