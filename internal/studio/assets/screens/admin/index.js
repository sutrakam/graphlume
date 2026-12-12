// Admin: who can use the shared server, and what they did. Tokens and the audit log need server identity data that
// this server does not have yet, so each panel shows Not available. The status strip reads /api/v1 and the capabilities.
//   #/admin/tokens   #/admin/audit
import { h, mount } from '../../core/h.js';
import { loadCss } from '../../core/css.js';
import { isAbort, BASE } from '../../core/api.js';
import { plural } from '../../core/format.js';
import { Page, PageHead, Card, CardHeader, NotAvailable, Skeleton, Segmented } from '../../components/index.js';
import { parseServerInfo } from './parse.js';

export const title = 'Admin';

const TABS = ['tokens', 'audit'];
const IDBASE = 'ad';
const IDENTITY = 'Turns on when the server has named users and access tokens (the identity phase of the server).';

export default async function admin(ctx) {
  await loadCss(new URL('./admin.css', import.meta.url));

  let tab = TABS.includes(ctx.params && ctx.params.tab) ? ctx.params.tab : 'tokens';

  const tabs = Segmented({ tabs: true,
    label: 'Admin views', idBase: IDBASE, selected: tab,
    items: [
      { id: 'tokens', label: 'Access tokens', href: ctx.href('/admin/tokens') },
      { id: 'audit', label: 'Audit log', href: ctx.href('/admin/audit') },
    ],
  });
  const panel = h('div', { class: 'ad-panel f1 c', role: 'tabpanel' });
  const strip = h('section', { class: 'card pad r ac g24 ad-strip', aria: { label: 'Server status' } }, Skeleton({ width: '320px', height: '16px' }));

  const el = Page({ class: 'ad-page' },
    PageHead({ title: 'Admin', sub: 'Control who can use the shared server, and see everything they did.', actions: tabs }),
    strip, panel);

  function show() {
    tabs.setSelected(tab);
    panel.id = `${IDBASE}-panel-${tab}`;
    panel.setAttribute('aria-labelledby', `${IDBASE}-tab-${tab}`);
    mount(panel, tab === 'audit' ? Audit() : Tokens());
  }

  function Tokens() {
    return h('div', { class: 'r g16 st fill' },
      Card({ column: true, class: 'f1', label: 'Access tokens' },
        h('div', { class: 'card-h' }, h('h2', { class: 'h2' }, 'Access tokens'), h('span', { class: 'sub sm' }, 'Each token has a role and an expiry')),
        h('div', { class: 'pad c f1 jc' }, NotAvailable({ enabledBy: IDENTITY, center: true }))),
      Card({ column: true, class: 'ad-side', label: 'Create a token' },
        h('div', { class: 'card-h' }, h('h2', { class: 'h2' }, 'Create a token')),
        h('div', { class: 'pad c f1 jc' }, NotAvailable({ enabledBy: 'Turns on with named users and access tokens, and with writes enabled.', center: true }))));
  }

  function Audit() {
    return Card({ column: true, class: 'f1', label: 'Everything that happened' },
      CardHeader({ title: 'Everything that happened' }),
      h('div', { class: 'pad c f1 jc' }, NotAvailable({ enabledBy: 'Turns on when the server records who did what (the identity phase of the server).', center: true })));
  }

  // ---- server status strip -----------------------------------------------------------------------
  async function loadStrip() {
    let info = null;
    try {
      const res = await fetch(BASE + '/api/v1', { headers: { Accept: 'application/json' }, credentials: 'same-origin', signal: ctx.signal });
      if (res.ok) info = parseServerInfo(await res.json());
    } catch (err) {
      if (isAbort(err)) return;
    }
    const tools = ctx.caps && ctx.caps.ok ? ctx.caps.tools.length : null;
    const links = [
      h('a', { class: 'lnk', href: info && info.openapi ? info.openapi : BASE + '/api/v1/openapi.json', target: '_blank', rel: 'noopener' }, 'API docs (OpenAPI)'),
      h('a', { class: 'lnk', href: BASE + '/api/v1', target: '_blank', rel: 'noopener' }, 'Agent connection URL'),
    ];
    if (!info) {
      mount(strip, h('div', { class: 'r ac g8' }, h('span', { class: 'dot crit', aria: { hidden: true } }), h('b', null, 'The server did not answer')), h('span', { class: 'sp' }), ...links);
      return;
    }
    const facts = [info.project ? info.project : null, info.profile ? 'profile ' + info.profile : null, tools !== null ? plural(tools, 'tool') : null, info.version ? 'version ' + info.version : null].filter(Boolean);
    mount(strip,
      h('div', { class: 'r ac g8' }, h('span', { class: 'dot ok', aria: { hidden: true } }), h('b', null, 'Server is running')),
      h('div', { class: 'vr ad-vr' }),
      h('span', { class: 'ink2' }, facts.join(' · ')),
      h('span', { class: 'sp' }), ...links);
  }

  show();
  loadStrip();
  return {
    el,
    update(c) {
      const t = TABS.includes(c.params && c.params.tab) ? c.params.tab : 'tokens';
      if (t !== tab) { tab = t; show(); }
    },
  };
}
