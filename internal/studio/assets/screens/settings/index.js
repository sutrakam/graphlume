// Settings (#/settings/<tab>): indexing, notifications and connections. A setting is shown only where a tool exposes it: the
// languages and the tools that proved their links come from `graph` and `coverage`. Everything else this server cannot read
// or change yet says "Not available on this server" with the one thing that turns it on. Controls that write are not drawn
// unless the server has writes on.
import { h, mount } from '../../core/h.js';
import { loadCss } from '../../core/css.js';
import { plural } from '../../core/format.js';
import { Page, PageHead, Card, CardHeader } from '../../components/card.js';
import { Tabs } from '../../components/tabs.js';
import { Row } from '../../components/row.js';
import { Chip } from '../../components/chip.js';
import { Button } from '../../components/button.js';
import { Table } from '../../components/table.js';
import { ConfidenceBadge } from '../../components/confidence-badge.js';
import { EmptyState } from '../../components/empty-state.js';
import { toolCaller, fill, box, loadLanguages } from '../overview/kit.js';
import { shareText, shortShare } from './parse.js';

export const title = 'Settings & admin';

const TABS = [{ id: 'indexing', label: 'Indexing' }, { id: 'notifications', label: 'Notifications' }, { id: 'connections', label: 'Connections' }];

/** A setting this server cannot read or change: the name, the one line that turns it on, and the calm Not available chip. */
const naRow = (title, enabledBy) => Row({ title, sub: enabledBy, class: 'st-row', trailing: Chip({ label: 'Not available', title: 'Not available on this server' }) });

/** @param {ScreenContext} ctx */
export default async function settings(ctx) {
  await loadCss(new URL('./settings.css', import.meta.url));
  let tab = ctx.params.tab || 'indexing';
  if (!TABS.some((t) => t.id === tab)) { tab = 'indexing'; ctx.navigate('/settings/indexing', undefined, { replace: true }); }
  const call = toolCaller(ctx);
  const has = (t) => ctx.hasTool(t);
  const settle = (p) => p.then((value) => ({ ok: true, value }), (error) => ({ ok: false, error }));

  const bar = h('div', { class: 'st-bar' },
    Tabs({ label: 'Settings sections', idBase: 'st', selected: tab, items: TABS.map((t) => ({ ...t, href: ctx.href('/settings/' + t.id) })) }),
    h('a', { class: 'st-admin', href: ctx.href('/admin') }, 'Access and audit', h('span', { class: 'n' }, 'Admin')));

  const panel = (id, ...kids) => h('div', { class: 'grid fill st-grid', role: 'tabpanel', id: 'st-panel-' + id, aria: { labelledby: 'st-tab-' + id } }, ...kids);

  // ---- indexing ---------------------------------------------------------------------------
  function indexing() {
    const toolsBody = box('c');
    fill(toolsBody, {
      job: () => loadLanguages(call, has),
      render: (rows) => {
        if (!rows.length) return box('pad', EmptyState({ title: 'No languages found yet', text: 'The index has no code definitions, so there is nothing to show.', action: { label: 'Set up this project', href: ctx.href('/setup/languages') } }));
        // a row opens that language in setup step 2, where its compiler tool is set up (a row never does nothing)
        const open = (r) => ctx.href('/setup/tools', { lang: String(r.id).toLowerCase() });
        const toolText = (r) => (r.tier === 'compiler' ? (r.tools.join(', ') || 'A compiler') + ' · every file'
          : r.tier === 'partial' ? (r.tools.join(', ') || 'A compiler') + ' · ' + shareText(r)
            : r.tier === 'unknown' ? 'Could not be read' : 'Read from the code (no compiler tool ran)');
        return Table({ caption: 'Languages and tools', rowKey: (r) => r.id, class: 'st-langs', onRowActivate: (r) => { window.location.hash = open(r); }, columns: [
          { key: 'name', label: 'Language', render: (r) => h('a', { class: 'b lnk', href: open(r), aria: { label: r.name + ': set up its compiler tool' } }, r.name) },
          { key: 'tool', label: 'Tool', render: (r) => h('span', { class: 'ink2', title: r.tier === 'partial' ? 'A compiler read ' + shareText(r) + '.' : undefined }, toolText(r)) },
          { key: 'quality', label: 'Answer quality', render: (r) => (r.tier === 'compiler' ? ConfidenceBadge({ grade: 'exact' })
            : r.tier === 'partial' ? h('span', { class: 'sub', title: 'Exact where the compiler read the file; graded link by link elsewhere.' }, 'Exact in ' + shortShare(r) + ' of files')
              : h('span', { class: 'sub', title: 'The index does not grade this language as a whole' }, '–')) },
          { key: 'status', label: 'Status', render: (r) => (r.tier === 'compiler' ? Chip({ label: 'Ready', tone: 'ok' })
            : r.tier === 'partial' ? Chip({ label: 'Partly checked', tone: 'warn' })
              : Chip({ label: r.tier === 'unknown' ? 'Not known' : 'Parsed only' })) },
        ], rows });
      },
      notAvailable: { enabledBy: 'Turns on when the server registers the graph or coverage tool.' },
    });
    return panel('indexing',
      Card({ column: true, label: 'Keeping the index fresh' }, CardHeader({ title: 'Keeping the index fresh' }),
        naRow('Update as files change', 'Turns on when the server reads the project’s settings.'),
        naRow('Update after every git pull or checkout', 'Turns on when the server reads the project’s settings.'),
        naRow('Pull the index CI built', 'Turns on when the server reads the project’s settings.')),
      Card({ column: true, label: 'What to leave out' }, CardHeader({ title: 'What to leave out' }),
        naRow('Patterns to skip', 'Turns on when the server reads the project’s settings.')),
      Card({ column: true, label: 'Languages and tools', class: 'st-wide st-tools' },
        CardHeader({ title: 'Languages and tools', actions: h('a', { class: 'lnk sm', href: ctx.href('/setup/languages') }, 'Run setup again') }), toolsBody));
  }

  // ---- notifications ----------------------------------------------------------------------
  const notifications = () => panel('notifications',
    Card({ column: true, label: 'What to be told about' }, CardHeader({ title: 'What to be told about' }),
      naRow('A rule starts failing', 'Turns on when the server keeps an event stream and per-user subscriptions.'),
      naRow('A reachable security advisory appears', 'Turns on when the server keeps an event stream and per-user subscriptions.'),
      naRow('Someone asks me to review a pull request', 'Turns on when the server keeps an event stream and per-user subscriptions.'),
      naRow('A weekly summary of changes', 'Turns on when the server keeps an event stream and per-user subscriptions.')),
    Card({ column: true, label: 'Where to send it' }, CardHeader({ title: 'Where to send it' }),
      naRow('In the app', 'Turns on when the server has an inbox to deliver to.'),
      naRow('Email', 'Turns on when the server has a delivery queue.'),
      naRow('Slack', 'Turns on when the server has a delivery queue.'),
      naRow('Webhook', 'Turns on when the server has a delivery queue.')));

  // ---- connections ------------------------------------------------------------------------
  const connections = () => panel('connections',
    Card({ column: true, label: 'Pull requests' }, CardHeader({ title: 'Pull requests' }),
      naRow('GitHub Action', 'Turns on when the server can serve the workflow to copy.'),
      naRow('Code scanning report', 'Turns on when the server can serve the step to copy.')),
    Card({ column: true, label: 'Editors and agents' }, CardHeader({ title: 'Editors and agents' }),
      Row({ title: 'Agent connections', sub: 'See which agents are connected and what they did.', class: 'st-row', trailing: Button({ label: 'Manage', size: 'sm', href: ctx.href('/agents') }) }),
      naRow('Open in editor', 'Turns on when the server knows which editor you use.')),
    Card({ column: true, label: 'Single sign-on and teams', class: 'st-wide' }, CardHeader({ title: 'Single sign-on and teams' }),
      naRow('Sign in with your company account', 'Today access is by token only. Turns on when the server has named users and groups.')));

  const body = { indexing, notifications, connections }[tab]();
  const el = Page({}, PageHead({ title: 'Settings and admin', sub: 'How this project is indexed, who is told what, and what it connects to.' }), bar, body);
  return { el };
}
