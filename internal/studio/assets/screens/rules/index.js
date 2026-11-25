// Rules and architecture: the team's standards, checked against the real code. Route #/rules/<id>.
// Reads: policy (policy check --json) and arch (arch --json). Both are read-only tools.
import { h, mount } from '../../core/h.js';
import { loadCss } from '../../core/css.js';
import { dataOf, isAbort, ToolNotRegisteredError } from '../../core/api.js';
import { number, plural, pathNodes } from '../../core/format.js';
import { Button, Chip, Card, CardHeader, Page, PageHead, Row, Table, EmptyState, NotAvailable, ErrorState, SkeletonLines, ConfidenceBadge, CodeBlock } from '../../components/index.js';
import { parsePolicy, parseArch, buildRules, layoutLayers, toSarif } from './parse.js';
import { downloadText } from '../../core/download.js';

export const title = 'Rules and architecture';

// The smallest useful rules block, from the policy documentation: what the empty state offers to show and copy.
const EXAMPLE = [
  'policy:',
  '  max_blast_radius:',
  '    symbols: 200',
  '    files: 40',
  '  no_new_cycles:',
  '    level: package',
  '  architecture:',
  '    severity: error',
];

export default async function rules(ctx) {
  await loadCss(new URL('./rules.css', import.meta.url));
  const body = h('div', { class: 'r g16 st fill rules-body' });
  const actions = h('div', { class: 'r g8 ac', 'data-slot': 'rule-actions' });
  const el = Page({ class: 'rules-page' }, PageHead({
    title: 'Rules and architecture',
    sub: 'Your team’s standards, checked against the real code on every change.',
    actions,
  }), body);

  let timer = setTimeout(() => mount(body, Card({ column: true, class: 'rules-nav' }, h('div', { class: 'pad' }, SkeletonLines({ widths: ['60%', '80%', '70%'], label: 'Loading rules' }))), Card({ column: true, class: 'f1' }, h('div', { class: 'pad' }, SkeletonLines({ widths: ['40%', '90%', '70%'], label: 'Loading the selected rule' })))), 150);
  const stopTimer = () => { clearTimeout(timer); timer = null; };
  let lastBuilt = null; // the rules on screen, for Download SARIF

  load();
  return { el, destroy: stopTimer };

  async function load() {
    const wantPolicy = ctx.hasTool('policy');
    const wantArch = ctx.hasTool('arch');
    if (!wantPolicy && !wantArch) {
      stopTimer();
      mount(body, Card({ pad: true, class: 'f1' }, NotAvailable({ feature: 'Rules and architecture', enabledBy: 'Turns on when the server registers the policy and arch tools.' })));
      return;
    }
    try {
      const [pol, arc] = await Promise.all([
        wantPolicy ? ctx.ask('policy', {}, { strict: true }).then(dataOf) : null,
        wantArch ? ctx.ask('arch', {}, { strict: true }).then(dataOf) : null,
      ]);
      stopTimer();
      render(parsePolicy(pol), parseArch(arc), { wantPolicy, wantArch });
    } catch (err) {
      if (isAbort(err)) return;
      stopTimer();
      mount(body, Card({ pad: true, class: 'f1' }, err instanceof ToolNotRegisteredError
        ? NotAvailable({ feature: 'Rules and architecture', enabledBy: 'Turns on when the server registers the policy and arch tools.' })
        : ErrorState({ error: err, onRetry: () => { mount(body); load(); } })));
    }
  }

  function render(policy, arch, have) {
    const built = buildRules(policy, arch);
    if (!built.rules.length) {
      // One action that moves the person forward: the block to add, ready to copy (nothing is written from here).
      const example = h('div', { class: 'c g12 rules-example', id: 'rules-example', hidden: true, role: 'region', aria: { label: 'Example rules block' } },
        CodeBlock({ label: 'Example rules for .graphlume.yml', lines: EXAMPLE.map((t, i) => ({ n: i + 1, spans: t })) }),
        h('div', { class: 'r g8' }, Button({ label: 'Copy the example', size: 'sm', icon: 'copy', onClick: copyExample })));
      const card = Card({ pad: true, class: 'f1 c g16' }, EmptyState({
        caption: 'No rules yet', icon: 'rules',
        title: 'No rules are configured for this project',
        text: 'Add a policy: block, or an architecture: block with the components and the boundaries between them, to .graphlume.yml. The next check lists them here.',
        action: { label: 'Show an example rules block', onClick: (e) => {
          example.hidden = !example.hidden;
          const btn = e && e.currentTarget;
          if (btn && btn.setAttribute) { btn.setAttribute('aria-expanded', String(!example.hidden)); btn.setAttribute('aria-controls', 'rules-example'); }
          if (!example.hidden) ctx.announce('Example rules block shown');
        } },
      }), example);
      mount(body, card);
      return;
    }
    const wanted = ctx.params && ctx.params.id;
    const selected = built.rules.find((r) => r.id === wanted) || built.rules.find((r) => r.tone === 'crit') || built.rules.find((r) => r.tone === 'warn') || built.rules[0];
    ctx.setTrail([{ label: 'Overview' }, { label: 'Rules' }, { label: selected.title }]);

    mount(actions,
      Chip({ tone: 'ok', label: built.counts.pass + ' pass' }),
      Chip({ tone: 'warn', label: plural(built.counts.warn, 'warning') }),
      Chip({ tone: 'crit', label: built.counts.fail + ' fail' }),
      ctx.writes ? Button({ label: 'Edit rules file', onClick: () => ctx.toast('Editing .graphlume.yml from Studio is not enabled yet; edit it locally.') }) : null);

    lastBuilt = built;
    mount(body, ruleList(built, selected), ruleDetail(selected, policy, arch, have));
  }

  async function copyExample() {
    const text = EXAMPLE.join('\n') + '\n';
    try {
      await navigator.clipboard.writeText(text);
      ctx.toast('Copied. Paste it into .graphlume.yml at the root of the repository.', { tone: 'ok' });
    } catch {
      downloadText('graphlume-rules.yml', text, 'text/yaml');
      ctx.announce('Downloaded graphlume-rules.yml');
    }
  }

  /** Every violation of the check as a SARIF file, built in the page from the answer on screen (nothing is written on the server). */
  function sarifButton() {
    const any = !!lastBuilt && lastBuilt.rules.some((r) => r.rows.length);
    return Button({
      label: 'Download SARIF', size: 'sm', disabled: !any, title: any ? undefined : 'Nothing breaks a rule, so there is nothing to report.',
      onClick: () => { downloadText('graphlume-rules.sarif', JSON.stringify(toSarif(lastBuilt), null, 2), 'application/sarif+json'); ctx.announce('Downloaded graphlume-rules.sarif'); },
    });
  }

  function ruleList(built, selected) {
    const parts = [];
    for (const g of built.groups) {
      parts.push(h('h2', { class: 'lbl rules-group' }, g.label));
      for (const r of g.rules) {
        parts.push(Row({
          lead: h('span', { class: 'dot ' + r.tone, 'aria-hidden': 'true' }),
          title: r.title, sub: r.sub || undefined, selected: r.id === selected.id,
          href: ctx.href(['rules', r.id]),
          trailing: r.count ? Chip({ tone: r.tone === 'ok' ? 'default' : r.tone, label: String(r.count), title: plural(r.count, 'violation') }) : [],
          class: 'rules-row',
        }));
      }
    }
    return h('nav', { class: 'card c rules-nav', 'aria-label': 'Rules' }, ...parts);
  }

  function ruleDetail(rule, policy, arch, have) {
    const tone = rule.tone;
    const status = tone === 'crit' ? 'Failing' : tone === 'warn' ? 'Warning' : 'Passing';
    let defOpen = false;
    const defPanel = h('div', { class: 'pad c g8 rules-def', hidden: true, id: 'rule-definition', role: 'region', aria: { label: 'Rule definition' } });
    const defBtn = Button({
      label: 'View rule definition', size: 'sm', pressed: false,
      onClick: () => {
        defOpen = !defOpen;
        defBtn.setAttribute('aria-pressed', String(defOpen));
        defPanel.hidden = !defOpen;
      },
    });
    mount(defPanel, ...definition(rule, policy, arch));

    const head = h('div', { class: 'pad c g8 rules-head' },
      h('div', { class: 'r ac g8' }, Chip({ tone: tone === 'ok' ? 'ok' : tone, label: status }), h('span', { class: 'lbl' }, 'Rule · ' + rule.kindLabel)),
      h('h2', { class: 'h1 rules-title' }, rule.headline),
      h('p', { class: 'sub rules-lede' }, rule.text));

    const diagram = rule.arch && arch && arch.components.length ? layerDiagram(arch) : null;
    const archNote = rule.arch && !diagram && have.wantArch === false ? h('p', { class: 'sub sm pad rules-note' }, 'The layer diagram needs the arch tool, which this server does not register.') : null;

    const table = rule.rows.length
      ? h('div', { class: 'c' },
        CardHeader({ title: plural(rule.rows.length, 'place') + ' that ' + (rule.rows.length === 1 ? 'breaks' : 'break') + ' the rule', sub: 'Fix these to make the check pass' }),
        Table({
          caption: 'Places that break ' + rule.title, rows: rule.rows, rowKey: (r, i) => String(i),
          columns: [
            { key: 'where', label: 'Where', mono: true, render: (r) => (r.where ? pathNodes(r.where) : '–') },
            { key: 'what', label: 'What happens', render: (r) => h('span', { class: 'ink2' }, r.what, ' ', r.confidence ? ConfidenceBadge({ grade: r.confidence }) : null) },
            { key: 'fix', label: 'Suggested fix', render: (r) => h('span', { class: 'ink2' }, r.fix || '–') },
            { key: 'go', label: h('span', { class: 'sr-only' }, 'Show on graph'), render: (r) => showOnGraph(r) },
          ],
        }))
      : h('div', { class: 'pad c g8' }, EmptyState({
        icon: 'check', title: rule.type === 'architecture' && !rule.count ? 'No call crosses a forbidden boundary' : 'Nothing breaks this rule',
        text: 'The check found no violation of this rule in the code it can see.',
      }));

    const foot = h('div', { class: 'r ac jb rules-foot' },
      h('span', { class: 'sub sm' }, 'Checked on every pull request' + (policy && policy.headRev ? ' · last check compared ' + policy.baseRev + ' with ' + policy.headRev : '')),
      h('div', { class: 'r g8' }, rule.type === 'contracts' ? Button({ label: 'Open the services map', size: 'sm', href: ctx.href('/services') }) : null, defBtn, sarifButton()));

    return h('section', { class: 'card f1 c rules-detail', 'aria-label': 'Selected rule' }, head, diagram, archNote, table, defPanel, foot);
  }

  function showOnGraph(r) {
    const q = {};
    if (r.focus) q.focus = r.focus;
    if (r.symbol) q.sel = r.symbol;
    return h('a', { class: 'lnk nw', href: ctx.href('/graph', q), aria: { label: 'Show on graph: ' + (r.where || r.what) } }, 'Show on graph');
  }

  function definition(rule, policy, arch) {
    const dl = [];
    const add = (k, v) => { if (v !== undefined && v !== null && v !== '') dl.push(h('div', { class: 'r g16' }, h('dt', { class: 'rules-dt lbl' }, k), h('dd', { class: 'rules-dd mono' }, v))); };
    add('Rule id', rule.id);
    add('Type', rule.type);
    if (policy) {
      const sev = [...new Set(policy.violations.filter((v) => v.rule === rule.type).map((v) => v.severity))];
      if (sev.length) add('Severity in the check', sev.join(', '));
      add('Compared', policy.baseRev + '..' + policy.headRev);
    }
    if (rule.arch && arch) {
      const mine = arch.violations.filter((v) => v.ruleId === rule.id);
      if (mine[0]) { add('Boundary', mine[0].fromComponent + ' → ' + mine[0].toComponent + ' (' + mine[0].verdict + ')'); add('Rule severity', mine[0].severity); }
      add('Components', arch.components.map((c) => c.name + ' (' + plural(c.files, 'file') + ', ' + plural(c.symbols, 'symbol') + ')').join(', '));
      add('Code outside every component', number(arch.unassigned) + ' symbols');
    }
    return [h('dl', { class: 'c g8 rules-dl' }, ...dl)];
  }

  function layerDiagram(arch) {
    const L = layoutLayers(arch);
    const bad = L.arcs.filter((a) => a.violation);
    const label = 'Layers: ' + arch.components.map((c) => c.name).join(', ') + '. '
      + (arch.crossings.filter((c) => !c.violation).map((c) => c.from + ' calls ' + c.to + ' (' + number(c.count) + ')').join('; ') || 'No allowed crossings.')
      + (bad.length ? ' Not allowed: ' + bad.map((a) => a.from + ' calls ' + a.to + ' directly (' + plural(a.count, 'call') + ')').join('; ') + '.' : '');
    const marker = (id, cls) => h('marker', { id, viewBox: '0 0 10 10', refX: 8, refY: 5, markerWidth: 7, markerHeight: 7, orient: 'auto' }, h('path', { d: 'M1 1l8 4-8 4z', class: cls }));
    const svg = h('svg', { viewBox: '0 0 ' + L.width + ' ' + L.height, width: '100%', height: L.height, class: 'rules-svg', role: 'img', aria: { label } },
      h('defs', null, marker('lay-mk-ok', 'lay-mk-ok'), marker('lay-mk-bad', 'lay-mk-bad')),
      L.arcs.map((a) => h('path', { d: a.d, class: a.violation ? 'lay-bad' : 'lay-ok', 'marker-end': a.violation ? 'url(#lay-mk-bad)' : 'url(#lay-mk-ok)' })),
      L.boxes.map((b) => h('g', null,
        h('rect', { x: b.x, y: b.y, width: b.w, height: b.h, rx: 10, class: 'lay-box' }),
        h('text', { x: b.cx, y: b.y + b.h / 2 + 5, class: 'lay-name', 'text-anchor': 'middle' }, b.name))),
      L.arcs.map((a) => {
        if (a.violation) {
          const t = plural(a.count, 'direct call');
          const w = t.length * 7 + 20;
          return h('g', null,
            h('rect', { x: a.labelX - w / 2, y: a.labelY - 11, width: w, height: 22, rx: 11, class: 'lay-pill' }),
            h('text', { x: a.labelX, y: a.labelY + 4, class: 'lay-pill-t', 'text-anchor': 'middle' }, t));
        }
        return a.count ? h('text', { x: a.labelX, y: a.labelY, class: 'lay-count', 'text-anchor': 'middle' }, number(a.count)) : null;
      }));
    return h('div', { class: 'rules-diagram' }, svg);
  }
}
