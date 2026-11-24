// Dependencies and security. Routes #/deps/advisories | packages | licenses (selection in ?advisory=).
// Reads: deps, vulns, sbom (and licenses when the server offers it). All read-only; Export SBOM only saves the sbom answer.
import { h, mount } from '../../core/h.js';
import { loadCss } from '../../core/css.js';
import { dataOf, isAbort, ToolNotRegisteredError } from '../../core/api.js';
import { number, plural, pathNodes } from '../../core/format.js';
import { Button, Chip, Card, CardHeader, Page, PageHead, Tabs, Table, Input, Meter, Kind, EmptyState, NotAvailable, ErrorState, SkeletonLines, ConfidenceBadge } from '../../components/index.js';
import { icons } from '../../core/icons.js';
import { parseDeps, summarizeDeps, packageSub, parseVulns, reachWord, severityWord, sortFindings, parseLicences, sourceWord, sbomText, SBOM_FILE, shares, licenceEvidence } from './parse.js';

export const title = 'Dependencies and security';

const TABS = ['advisories', 'packages', 'licenses'];
const PAGE = 50;
const CACHE_MS = 30000;
let cache = null; // { at, parts }

const FAMILY = [
  { id: 'permissive', label: 'Permissive', tone: 'ok' },
  { id: 'weak', label: 'Weak copyleft', tone: 'acc' },
  { id: 'strong', label: 'Strong copyleft, review', tone: 'warn' },
  { id: 'unknown', label: 'Other or unrecognised', tone: 'crit' },
  { id: 'none', label: 'No licence recorded', tone: '' },
];


const SORTS = [{ id: 'reach', label: 'Reachable first' }, { id: 'name', label: 'Package name' }];

export default async function deps(ctx) {
  await loadCss(new URL('./deps.css', import.meta.url));
  const tab = TABS.includes(ctx.params && ctx.params.tab) ? ctx.params.tab : 'advisories';
  const actions = h('div', { class: 'r g8 ac' });
  const body = h('div', { class: 'c g16 fill deps-body' });
  const tabsHost = h('div', { class: 'c' });
  const el = Page({ class: 'deps-page' }, PageHead({ title: 'Dependencies and security', sub: 'What your code is built on, and which known problems your real code paths can actually reach.', actions }), tabsHost, body);
  let parts = null;
  let moreCount = PAGE;
  let licMore = PAGE;
  let filter = '';
  let sortId = 'reach';
  let menuOpen = false;

  const timer = setTimeout(() => mount(body, h('div', { class: 'grid cols-4' }, [1, 2, 3, 4].map(() => Card({ pad: true }, SkeletonLines({ widths: ['30%', '80%'], label: 'Loading' })))), Card({ pad: true }, SkeletonLines({ widths: ['40%', '90%', '70%'], label: 'Loading dependencies' }))), 150);
  drawChrome(null);
  load();
  return { el, update, destroy: () => clearTimeout(timer) };

  function update(next) { ctx = next; if (parts) drawBody(); }

  async function fetchPart(name, args) {
    if (!ctx.hasTool(name)) return { state: 'na' };
    try { return { state: 'ok', answer: await ctx.ask(name, args || {}, { strict: true }) }; } catch (err) {
      if (isAbort(err)) throw err;
      return err instanceof ToolNotRegisteredError ? { state: 'na' } : { state: 'err', error: err };
    }
  }

  async function load(force) {
    if (!force && cache && Date.now() - cache.at < CACHE_MS && !ctx.writes) { parts = cache.parts; clearTimeout(timer); drawChrome(parts); drawBody(); return; }
    try {
      const [d, v, l] = await Promise.all([fetchPart('deps'), fetchPart('vulns'), fetchPart('licenses')]);
      parts = {
        deps: d.state === 'ok' ? { state: 'ok', data: parseDeps(dataOf(d.answer)) } : d,
        vulns: v.state === 'ok' ? { state: 'ok', data: parseVulns(dataOf(v.answer)) } : v,
        licences: l.state === 'ok' ? { state: 'ok', data: parseLicences(dataOf(l.answer)) } : l,
      };
      cache = { at: Date.now(), parts };
      clearTimeout(timer);
      drawChrome(parts);
      drawBody();
    } catch (err) { if (!isAbort(err)) { clearTimeout(timer); mount(body, Card({ pad: true }, ErrorState({ error: err, onRetry: () => load(true) }))); } }
  }

  function href(t, q) { return ctx.href(['deps', t], q); }

  function drawChrome(p) {
    const advisories = p && p.vulns.state === 'ok' && p.vulns.data && p.vulns.data.checked ? p.vulns.data.findings.length : undefined;
    const packages = p && p.deps.state === 'ok' ? p.deps.data.packages.length : undefined;
    mount(tabsHost, Tabs({
      label: 'Dependencies sections', idBase: 'deps', selected: tab,
      items: [
        { id: 'advisories', label: 'Security advisories', count: advisories === undefined ? undefined : number(advisories), href: href('advisories') },
        { id: 'packages', label: 'All dependencies', count: packages === undefined ? undefined : number(packages), href: href('packages') },
        { id: 'licenses', label: 'Licences', href: href('licenses') },
      ],
    }));
    const canSbom = ctx.hasTool('sbom');
    mount(actions,
      canSbom ? Button({ label: 'Export SBOM', onClick: exportSbom }) : null,
      Button({ label: 'Licence report', href: href('licenses') }));
  }

  async function exportSbom() {
    try {
      const a = await ctx.ask('sbom', {}, { strict: true });
      const text = sbomText(a);
      const url = URL.createObjectURL(new Blob([text], { type: 'application/vnd.cyclonedx+json' }));
      const link = h('a', { href: url, download: SBOM_FILE });
      document.body.appendChild(link); link.click(); link.remove();
      setTimeout(() => URL.revokeObjectURL(url), 10000);
      ctx.toast('SBOM saved as ' + SBOM_FILE + '.', { tone: 'ok' });
    } catch (err) { if (!isAbort(err)) ctx.toast('The SBOM could not be exported: ' + (err && err.message ? err.message : 'unknown error'), { tone: 'crit' }); }
  }

  function panel(...kids) {
    return h('div', { role: 'tabpanel', id: 'deps-panel-' + tab, class: 'c g16 f1 deps-panel', aria: { labelledby: 'deps-tab-' + tab } }, ...kids);
  }

  function drawBody() {
    if (tab === 'advisories') mount(body, panel(...advisories()));
    else if (tab === 'packages') mount(body, panel(...packages()));
    else mount(body, panel(...licences()));
  }

  // ---- shared states -----------------------------------------------------------------------------

  function unavailable(part, feature, tool) {
    if (part.state === 'na') return Card({ pad: true, class: 'f1' }, NotAvailable({ feature, enabledBy: 'Turns on when the server registers the ' + tool + ' tool.' }));
    return Card({ pad: true, class: 'f1' }, ErrorState({ error: part.error, onRetry: () => { mount(body); load(true); } }));
  }

  // ---- advisories ---------------------------------------------------------------------------------

  function advisories() {
    const part = parts.vulns;
    if (part.state !== 'ok') return [unavailable(part, 'Security advisories', 'vulns')];
    const v = part.data;
    if (!v) return [Card({ pad: true, class: 'f1' }, EmptyState({ icon: 'dependencies', title: 'The advisory check returned nothing readable', text: 'Try again after the next index run.' }))];
    if (!v.checked) return [uncheckedCard(v)];
    ctx.setTrail([{ label: 'Overview' }, { label: 'Dependencies' }, ...(selectedFinding(v) ? [{ label: selectedFinding(v).package.name }] : [])]);
    const s = v.summary;
    const tiles = h('div', { class: 'grid cols-4' },
      kpi(s.referenced, 'An affected package whose advisory symbol your code uses', s.referenced ? 'crit' : ''),
      kpi(s.imported + s.unknownUse, 'Affected, imported or not known to be unused', (s.imported + s.unknownUse) ? 'warn' : ''),
      kpi(s.notImported, 'Affected but not imported by your code', 'ok'),
      kpi(s.couldNotCompare, 'Versions that could not be compared with an advisory', ''));
    const sorted = sortFindings(v.findings, sortId);
    const sel = selectedFinding(v);
    const table = Card({ column: true, class: 'f1 deps-table', label: 'Advisories' },
      CardHeader({ title: 'Advisories, most urgent first', actions: sortMenu() }),
      v.findings.length
        ? Table({
          caption: 'Advisories', rows: sorted, rowKey: (r) => r.key, selectedKey: sel ? sel.key : undefined,
          onRowActivate: (r) => ctx.setQuery({ advisory: r.key }),
          columns: [
            { key: 'package', label: 'Package', render: (r) => h('a', { class: 'c lnk-row', href: href('advisories', { advisory: r.key }), aria: { label: r.package.name + ' ' + r.package.version + ', ' + r.id } }, h('span', { class: 'mono b' }, r.package.name), h('span', { class: 'sub sm' }, [r.package.version, r.id].filter(Boolean).join(' · '))) },
            { key: 'sev', label: 'Severity', render: (r) => { const w = severityWord(r.severity); return Chip({ tone: w.tone, label: w.label, title: w.title || undefined }); } },
            { key: 'reach', label: h('span', { class: 'r ac g8' }, 'Is it reached?', Chip({ tone: 'warn', label: 'Partial', title: 'Read from imports and recorded symbol references only: never from a running request.' })), render: (r) => { const w = reachWord(r.reach.state); return Chip({ tone: w.tone, label: w.label + (r.reach.state === 'referenced' || r.reach.state === 'imported_symbol_use_unknown' ? ' · ' + plural(r.reach.count, 'file') : '') }); } },
            { key: 'fix', label: 'Fixed in', mono: true, render: (r) => r.fixedIn[0] || '–' },
          ],
        })
        : h('div', { class: 'pad' }, EmptyState({ icon: 'check', title: 'No declared dependency is named by an advisory', text: 'Checked ' + plural(s.dependencies, 'declared dependency', 'declared dependencies') + ' against ' + plural(s.advisories, 'advisory', 'advisories') + '. Packages that only a lockfile names are not examined.' })),
      caveats(v));
    const aside = h('aside', { class: 'c g16 deps-aside' }, sel ? selectedCard(sel) : null, licenceCard());
    return [tiles, h('div', { class: 'r g16 st fill' }, table, aside)];
  }

  function kpi(value, label, tone) {
    return h('div', { class: 'card kpi' }, h('span', { class: 'med deps-kpi-' + (tone || 'plain') }, number(value)), h('span', { class: 'sub sm' }, label));
  }

  function selectedFinding(v) {
    const key = ctx.query.advisory;
    return v.findings.find((f) => f.key === key) || (v.findings.length ? sortFindings(v.findings, sortId)[0] : null);
  }

  function sortMenu() {
    const cur = SORTS.find((s) => s.id === sortId);
    const wrap = h('div', { class: 'deps-menu' });
    const btn = Button({ label: 'Show: ' + cur.label.toLowerCase(), size: 'sm', onClick: () => { menuOpen = !menuOpen; list.hidden = !menuOpen; btn.setAttribute('aria-expanded', String(menuOpen)); } }, icons.chevronDown({ size: 's' }));
    btn.setAttribute('aria-haspopup', 'true'); btn.setAttribute('aria-expanded', String(menuOpen));
    const list = h('div', { class: 'deps-menu-list card', role: 'group', hidden: !menuOpen, aria: { label: 'Order advisories' } },
      SORTS.map((s) => h('button', { type: 'button', class: 'deps-menu-item', aria: { pressed: s.id === sortId }, on: { click: () => { sortId = s.id; menuOpen = false; drawBody(); } } }, s.label)));
    list.addEventListener('keydown', (e) => { if (e.key === 'Escape') { menuOpen = false; list.hidden = true; btn.setAttribute('aria-expanded', 'false'); btn.focus(); } });
    wrap.append(btn, list);
    return wrap;
  }

  function uncheckedCard(v) {
    return Card({ column: true, class: 'f1', label: 'Advisory check' },
      h('div', { class: 'pad c g12 deps-unchecked' },
        EmptyState({
          caption: 'Not checked yet', icon: 'dependencies', title: 'No advisories have been supplied',
          text: plural(v.declared, 'declared dependency', 'declared dependencies') + ' ' + (v.declared === 1 ? 'is' : 'are') + ' ready to check. GraphLume never downloads vulnerability data and ships none: a list built into a program is out of date the day it is built.',
        }),
        v.how.length ? h('div', { class: 'c g8' }, h('span', { class: 'lbl' }, 'Where to get advisories'), h('ul', { class: 'deps-how c g8' }, v.how.map((t) => h('li', { class: 'sub' }, t)))) : null));
  }

  function selectedCard(f) {
    const sev = severityWord(f.severity);
    const reach = reachWord(f.reach.state);
    const sites = f.reach.refs.length || f.reach.files.length;
    const chain = sites
      ? h('div', { class: 'pad c g8 deps-sec' },
        h('span', { class: 'lbl' }, 'How your code reaches it'),
        h('div', { class: 'c g8' },
          f.reach.refs.slice(0, 5).map((r) => h('a', { class: 'r ac g8 deps-step', href: ctx.href(['symbol', r.symbol]) }, Kind({ kind: 'fn' }), h('span', { class: 'mono sm' }, r.symbol), h('span', { class: 'sub sm' }, r.file + ':' + r.line))),
          f.reach.files.slice(0, 5).map((r) => h('a', { class: 'r ac g8 deps-step', href: ctx.href('/graph', { focus: dirOf(r.file) }) }, Kind({ kind: 'pk' }), h('span', { class: 'mono sm' }, pathNodes(r.file + ':' + r.line)))),
          f.reach.count > f.reach.files.length ? h('span', { class: 'sub sm' }, 'Showing ' + number(f.reach.files.length) + ' of ' + number(f.reach.count) + ' importing files.') : null),
        h('span', { class: 'sub sm' }, reach.text + (f.reach.mapping ? ' Import match: ' + f.reach.mapping + '.' : '')))
      : h('div', { class: 'pad c g8 deps-sec' }, h('span', { class: 'lbl' }, 'How your code reaches it'), h('p', { class: 'sub' }, reach.text || 'The index shows no import of this package.'));
    return Card({ column: true, label: 'Selected advisory' },
      h('div', { class: 'pad c g8 deps-sec' },
        h('div', { class: 'r ac g8' }, Chip({ tone: sev.tone, label: sev.label, title: sev.title || undefined }), h('span', { class: 'lbl' }, 'Selected advisory')),
        h('span', { class: 'b deps-title' }, f.package.name + (f.package.version ? ' ' + f.package.version : '')),
        f.summary ? h('p', { class: 'deps-para' }, f.summary) : null,
        h('p', { class: 'sub sm' }, f.id + (f.aliases.length ? ' · ' + f.aliases.join(', ') : '') + ' · ' + f.reason)),
      chain,
      h('div', { class: 'pad r g8 w deps-sec' },
        f.fixedIn[0] ? Chip({ tone: 'ok', label: 'Fixed in ' + f.fixedIn[0] }) : null,
        ctx.writes && f.fixedIn[0] ? Button({ label: 'Upgrade to ' + f.fixedIn[0], variant: 'primary' }) : null,
        Button({ label: 'Context pack for the fix', href: ctx.href('/pack', { task: 'Upgrade ' + f.package.name + (f.fixedIn[0] ? ' to ' + f.fixedIn[0] : '') }) })));
  }

  function dirOf(p) { const i = p.lastIndexOf('/'); return i < 0 ? '' : p.slice(0, i); }

  function caveats(v) {
    if (!v.caveats.length) return null;
    let open = false;
    const list = h('ul', { class: 'deps-how c g8', id: 'deps-caveats-list' }, v.caveats.map((t) => h('li', { class: 'sub sm' }, t)));
    const host = h('div', { class: 'c g8 deps-caveats' });
    const btn = Button({ label: 'What this check does not cover', size: 'sm', onClick: () => { open = !open; btn.setAttribute('aria-expanded', String(open)); draw(); } });
    btn.setAttribute('aria-expanded', 'false'); btn.setAttribute('aria-controls', 'deps-caveats-list');
    function draw() { mount(host, h('div', { class: 'r' }, btn), open ? list : null); }
    draw();
    return host;
  }

  // ---- licences ------------------------------------------------------------------------------------

  function licenceCard() {
    const lc = parts.licences;
    const head = h('span', { class: 'lbl' }, 'Licences at a glance');
    if (lc.state !== 'ok') return Card({ pad: true, class: 'c g8', label: 'Licences at a glance' }, head, h('p', { class: 'sub sm' }, 'Needs the licenses tool, which this server does not register.'));
    const d = lc.data;
    if (!d || !d.read || !d.withLicence) {
      return Card({ pad: true, class: 'c g8', label: 'Licences at a glance' }, head,
        h('p', { class: 'sub sm' }, 'GraphLume reads no licence text, so there is no licence mix to show for the ' + plural(d ? d.total : 0, 'declared dependency', 'declared dependencies') + '.'),
        Button({ label: 'See the licence report', size: 'sm', href: href('licenses') }));
    }
    return Card({ pad: true, class: 'c g8', label: 'Licences at a glance' }, head, licenceBar(d), licenceLegend(d));
  }

  function licenceBar(d) {
    return Meter({ label: 'Licence mix of ' + plural(d.total, 'dependency', 'dependencies'), max: d.total, size: 'lg', segments: FAMILY.filter((f) => f.id !== 'none' && d.families[f.id]).map((f) => ({ value: d.families[f.id], tone: f.tone, label: f.label + ' ' + d.families[f.id] })) });
  }

  function licenceLegend(d) {
    // Largest-remainder rounding, so the shares shown always add up to 100%.
    const pct = shares(Object.fromEntries(FAMILY.map((f) => [f.id, d.families[f.id] || 0])));
    return h('div', { class: 'r g12 w sm ink2' }, FAMILY.filter((f) => d.families[f.id]).map((f) => h('span', { class: f.tone === 'crit' ? 'crit-ink' : '' }, f.label + ' ' + pct[f.id] + '%')));
  }

  function licences() {
    const lc = parts.licences;
    if (lc.state !== 'ok') return [unavailable(lc, 'Licences', 'licenses')];
    const d = lc.data;
    ctx.setTrail([{ label: 'Overview' }, { label: 'Dependencies' }, { label: 'Licences' }]);
    if (!d || !d.rows.length) return [Card({ pad: true, class: 'f1' }, EmptyState({ icon: 'dependencies', title: 'No declared dependencies', text: 'The index lists none, so there are no licences to report.' }))];
    const summary = Card({ pad: true, class: 'c g12 f1', label: 'Licence status' },
      h('span', { class: 'lbl' }, d.read ? 'Licences at a glance' : 'What GraphLume knows about licences'),
      d.read && d.withLicence ? [licenceBar(d), licenceLegend(d)] : null,
      d.note ? h('p', { class: 'deps-para' }, d.note) : null,
      h('div', { class: 'r g12 w sm ink2' }, d.byEcosystem.map((e) => h('span', null, e.ecosystem + ' ' + number(e.count)))),
      d.bySource.length ? h('div', { class: 'r g12 w sm ink2' }, h('span', { class: 'b' }, 'Read from'), d.bySource.map((e) => h('span', null, (sourceWord(e.key) || 'Not found') + ' ' + number(e.count)))) : null,
      d.byConfidence.length ? h('div', { class: 'r g8 ac w sm ink2' }, h('span', { class: 'b' }, 'How sure'), d.byConfidence.map((e) => h('span', { class: 'r g4 ac' }, ConfidenceBadge({ grade: e.key }), number(e.count)))) : null);
    // A row opens its evidence: the licence, where it was read, the file and how sure the reading is.
    const sel = d.rows.find((r) => r.key === ctx.query.licence) || null;
    if (sel && d.rows.indexOf(sel) >= licMore) licMore = Math.ceil((d.rows.indexOf(sel) + 1) / PAGE) * PAGE;
    const tableHost = h('div', { class: 'c f1' });
    const draw = () => {
      const shown = d.rows.slice(0, licMore);
      mount(tableHost,
        Table({
          caption: 'Declared dependencies and their licences', rows: shown, rowKey: (r) => r.key, dense: true,
          selectedKey: sel ? sel.key : undefined,
          onRowActivate: (r) => ctx.setQuery({ licence: r.key }),
          columns: [
            { key: 'name', label: 'Package', render: (r) => h('a', { class: 'c lnk-row', href: href('licenses', { licence: r.key }), aria: { label: r.name + ' ' + r.version + ': licence evidence' } }, h('span', { class: 'mono b' }, r.name), h('span', { class: 'sub sm' }, r.version + (r.direct ? '' : ' · indirect'))) },
            { key: 'eco', label: 'Ecosystem', render: (r) => r.ecosystem },
            { key: 'manifest', label: 'Declared in', mono: true, render: (r) => pathNodes(r.manifest + (r.line ? ':' + r.line : '')) },
            { key: 'lic', label: 'Licence', render: (r) => (r.licence
              ? h('span', { class: 'r g8 ac w' }, h('span', { class: 'mono' }, r.licence), r.grade ? ConfidenceBadge({ grade: r.grade }) : null)
              : h('span', { class: 'c g4 deps-unknown' }, Chip({ label: r.source === 'first-party' ? 'First-party, no licence file' : 'Unknown' }), r.reason ? h('span', { class: 'sub sm deps-reason' }, r.reason) : null)) },
            { key: 'src', label: 'Read from', render: (r) => (r.licence && sourceWord(r.source) ? h('span', { class: 'sub sm', title: r.path || undefined }, sourceWord(r.source)) : h('span', { class: 'mut' }, '–')) },
          ],
        }),
        h('div', { class: 'r ac jb deps-foot' }, h('span', { class: 'sub sm' }, 'Showing ' + number(shown.length) + ' of ' + number(d.rows.length)),
          shown.length < d.rows.length ? Button({ label: 'Show ' + Math.min(PAGE, d.rows.length - shown.length) + ' more', size: 'sm', onClick: () => { licMore += PAGE; draw(); } }) : null));
    };
    draw();
    const table = Card({ column: true, class: 'f1', label: 'Declared dependencies and their licences' },
      CardHeader({ title: 'Declared dependencies', sub: 'Select a row to see where its licence was read' }), tableHost);
    // The evidence sits beside the summary, so the table keeps the page's full width.
    return [h('div', { class: 'r g16 st' }, h('div', { class: 'c f1 deps-lic-sum' }, summary), h('aside', { class: 'c g16 deps-aside' }, evidenceCard(sel))), table];
  }

  function evidenceCard(r) {
    if (!r) {
      return Card({ pad: true, class: 'c g8 f1', label: 'Licence evidence' }, h('span', { class: 'lbl' }, 'Licence evidence'),
        h('p', { class: 'sub' }, 'Select a dependency to see its licence, where it was read, the file and how sure the reading is.'));
    }
    return Card({ column: true, class: 'f1', label: 'Licence evidence' },
      h('div', { class: 'pad c g8 deps-sec' },
        h('span', { class: 'lbl' }, 'Licence evidence'),
        h('span', { class: 'b deps-title mono' }, r.name + (r.version ? ' ' + r.version : '')),
        h('div', { class: 'r g8 ac w' }, r.licence ? Chip({ tone: r.family === 'permissive' ? 'ok' : r.family === 'strong' || r.family === 'unknown' ? 'warn' : '', label: r.licence }) : Chip({ label: r.source === 'first-party' ? 'First-party, no licence file' : 'Unknown' }), r.grade ? ConfidenceBadge({ grade: r.grade }) : null)),
      h('dl', { class: 'pad c g8 deps-sec deps-dl' }, licenceEvidence(r).map(([k, v]) => h('div', { class: 'c g4' }, h('dt', { class: 'lbl' }, k), h('dd', { class: k === 'File' || k === 'Declared in' ? 'mono sm deps-dd' : 'sm deps-dd' }, v)))));
  }

  // ---- all dependencies ----------------------------------------------------------------------------

  function packages() {
    const part = parts.deps;
    if (part.state !== 'ok') return [unavailable(part, 'All dependencies', 'deps')];
    const all = part.data.packages;
    const s = summarizeDeps(all);
    ctx.setTrail([{ label: 'Overview' }, { label: 'Dependencies' }, { label: 'All dependencies' }]);
    if (!all.length) return [Card({ pad: true, class: 'f1' }, EmptyState({ icon: 'dependencies', title: 'No dependencies are declared', text: 'GraphLume reads go.mod, package.json, pom.xml, build.gradle, requirements.txt, pyproject.toml and Cargo.toml. None was found in this index.' }))];
    const tiles = h('div', { class: 'grid cols-4' },
      kpi(s.declared, 'Declared dependencies in ' + plural(s.ecosystems.length, 'ecosystem') + ' (' + s.ecosystems.join(', ') + ')', ''),
      kpi(s.runtime, 'Used at run time', ''),
      kpi(s.imported, 'Imported by at least one indexed file', 'ok'),
      kpi(s.notImported, 'Imported by no indexed file', s.notImported ? 'warn' : ''));
    const input = Input({ label: 'Filter dependencies', value: filter, placeholder: 'Filter by name or manifest', icon: 'search', onInput: (v) => { filter = v; moreCount = PAGE; draw(); } });
    const field = input.input || input.querySelector('input');
    // Escape clears the filter, like the Clear filter action; focus stays in the field.
    field.addEventListener('keydown', (e) => { if (e.key === 'Escape' && field.value) { e.preventDefault(); e.stopPropagation(); clearFilter(); } });
    function clearFilter() { filter = ''; field.value = ''; moreCount = PAGE; draw(); field.focus(); ctx.announce('Filter cleared'); }
    const tableHost = h('div', { class: 'c f1' });
    const draw = () => {
      const q = filter.trim().toLowerCase();
      const m = q ? all.filter((p) => p.name.toLowerCase().includes(q) || p.manifest.toLowerCase().includes(q)) : all;
      const sh = m.slice(0, moreCount);
      mount(tableHost,
        m.length ? Table({
          caption: 'All declared dependencies', rows: sh, rowKey: (r) => r.key,
          columns: [
            // The declaration itself (manifest and line), so the symbol view opens this one and never asks which.
            { key: 'name', label: 'Package', render: (r) => h('a', { class: 'c lnk-row', href: ctx.href(['symbol', r.name], r.manifest ? { path: r.manifest, line: r.line || undefined } : {}) }, h('span', { class: 'mono b' }, r.name), h('span', { class: 'sub sm' }, r.version + (r.indirect ? ' · indirect' : ''))) },
            { key: 'eco', label: 'Ecosystem', render: (r) => r.ecosystem },
            { key: 'scope', label: 'Scope', render: (r) => Chip({ label: r.scope || '–' }) },
            { key: 'manifest', label: 'Declared in', mono: true, render: (r) => pathNodes(r.manifest + (r.line ? ':' + r.line : '')) },
            { key: 'imp', label: 'Imported by', align: 'right', render: (r) => r.importers ? plural(r.importers, 'file') : Chip({ tone: 'warn', label: 'No file' }) },
          ],
        }) : h('div', { class: 'pad' }, EmptyState({ icon: 'search', title: 'No dependency matches that filter', text: 'Clear the filter to see all ' + number(all.length) + '.', action: { label: 'Clear filter', onClick: clearFilter } })),
        h('div', { class: 'r ac jb deps-foot' }, h('span', { class: 'sub sm' }, 'Showing ' + number(sh.length) + ' of ' + number(m.length) + (m.length !== all.length ? ' matching (of ' + number(all.length) + ')' : '')),
          sh.length < m.length ? Button({ label: 'Show ' + Math.min(PAGE, m.length - sh.length) + ' more', size: 'sm', onClick: () => { moreCount += PAGE; draw(); } }) : null));
    };
    const card = Card({ column: true, class: 'f1', label: 'Declared dependencies' }, CardHeader({ title: 'Declared dependencies', sub: 'Only what manifests name; lockfile-only packages are not listed', actions: h('div', { class: 'deps-filter' }, input) }), tableHost);
    draw();
    return [tiles, card];
  }
}
