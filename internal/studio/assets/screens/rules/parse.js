// Parsers for the Rules and architecture screen. Pure functions, no DOM.
//
// Inputs are the `result` of two read-only tools whose answers equal the CLI's --json output:
//   policy  ('graphlume policy check --format json')  { evaluated, violations, base_rev, head_rev, errors, warnings, passed }
//   arch    ('graphlume arch --json')                 { architecture_declared, components, crossings, violations, ... }
// Nothing here invents a figure: every count is read from, or counted in, those answers.

const arr = (v) => (Array.isArray(v) ? v : []);
const str = (v) => (typeof v === 'string' ? v : '');
const num = (v) => (Number.isFinite(Number(v)) ? Number(v) : 0);

/** @param {any} data the `result` of the policy tool */
export function parsePolicy(data) {
  if (!data || typeof data !== 'object') return null;
  const violations = arr(data.violations).map((v) => ({
    rule: str(v.rule),
    ruleId: str(v.rule_id),
    severity: str(v.severity) || 'error',
    message: str(v.message),
    path: str(v.path),
    line: num(v.line),
    confidence: str(v.confidence),
    evidence: arr(v.evidence).map((e) => ({ path: str(e.path), line: num(e.line), detail: str(e.detail) })),
  }));
  return {
    evaluated: arr(data.evaluated).map(String),
    violations,
    baseRev: str(data.base_rev),
    headRev: str(data.head_rev),
    errors: num(data.errors),
    warnings: num(data.warnings),
    passed: data.passed !== false,
  };
}

/** @param {any} data the `result` of the arch tool */
export function parseArch(data) {
  if (!data || typeof data !== 'object') return null;
  return {
    declared: data.architecture_declared === true,
    components: arr(data.components).map((c) => ({ name: str(c.name), symbols: num(c.symbols), files: num(c.files) })),
    crossings: arr(data.crossings).map((c) => ({
      from: str(c.from), to: str(c.to), count: num(c.count), violation: c.violation === true, weakest: str(c.weakest_confidence),
    })),
    violations: arr(data.violations).map((v) => ({
      ruleId: str(v.rule_id), severity: str(v.severity), verdict: str(v.verdict),
      fromComponent: str(v.from_component), toComponent: str(v.to_component),
      fromSymbol: str(v.from_symbol), toSymbol: str(v.to_symbol), kind: str(v.kind),
      confidence: str(v.confidence), file: str(v.file_path), line: num(v.line), detail: str(v.detail),
    })),
    unassigned: num(data.unassigned_symbols),
    edges: num(data.edges_considered),
    rulesEvaluated: num(data.rules_evaluated),
  };
}

/** 'handlers-never-touch-the-database' -> 'Handlers never touch the database'. */
export function humanize(id) {
  const s = String(id || '').replace(/[-_.]+/g, ' ').trim();
  return s ? s[0].toUpperCase() + s.slice(1) : '';
}

/** The four rule types of `policy:` and where each is listed. Copy explains the type in plain words. */
export const TYPES = {
  architecture: {
    group: 'structure', title: 'Architecture boundaries', kindLabel: 'Architecture',
    headline: 'Code stays inside the layers the team declared',
    text: 'Each part of the code may call only the parts the architecture allows. A call that crosses a forbidden boundary is a violation.',
  },
  no_new_cycles: {
    group: 'structure', title: 'No new dependency cycles', kindLabel: 'Cycles',
    headline: 'A change must not sit inside a dependency cycle',
    text: 'Two parts that depend on each other cannot be changed, tested or released apart. Every cycle that a changed file takes part in is reported.',
  },
  max_blast_radius: {
    group: 'size', title: 'A change stays small', kindLabel: 'Size of change',
    headline: 'A change may not put more code at risk than the bound allows',
    text: 'Counts the functions and files that depend on what changed. A change above the bound fails the check.',
  },
  contracts: {
    group: 'contracts', title: 'Calls match a real route', kindLabel: 'Contracts',
    headline: 'Every HTTP call must meet a route that answers it',
    text: 'Compares the calls one service makes with the routes another declares, and fails on the kinds of mismatch the rule lists.',
  },
};

export const GROUPS = [
  { id: 'structure', label: 'Structure' },
  { id: 'contracts', label: 'Contracts' },
  { id: 'size', label: 'Size of change' },
  { id: 'other', label: 'Other rules' },
];

/** error -> crit, warning -> warn, nothing -> ok. */
export function toneOf(severities) {
  const s = arr(severities).map((x) => String(x).toLowerCase());
  if (s.includes('error')) return 'crit';
  if (s.includes('warning')) return 'warn';
  return 'ok';
}

function dirOf(path) {
  const i = String(path).lastIndexOf('/');
  return i < 0 ? '' : path.slice(0, i);
}

/**
 * A hint for a forbidden crossing A -> B, drawn only from the declared crossings: if A already calls a component C and
 * C calls B, say so. Returns '' when the data shows no such route.
 */
export function suggestFix(arch, from, to) {
  if (!arch) return '';
  const allowed = arch.crossings.filter((c) => !c.violation);
  const via = allowed.filter((c) => c.from === from && c.to !== to && allowed.some((d) => d.from === c.to && d.to === to));
  if (!via.length) return '';
  via.sort((a, b) => b.count - a.count);
  const mid = via[0].to;
  return 'Go through ' + mid + ', which already calls ' + to + '.';
}

/** The row for one architecture violation: where, what happens, the data-derived fix, and the graph focus. */
function archRow(v, arch) {
  const verb = v.kind === 'CALLS' ? 'calls' : v.kind ? v.kind.toLowerCase() : 'reaches';
  return {
    where: v.file ? v.file + (v.line ? ':' + v.line : '') : '',
    file: v.file, line: v.line,
    what: v.fromSymbol && v.toSymbol ? v.fromSymbol + ' ' + verb + ' ' + v.toSymbol + ' in ' + v.toComponent : v.fromComponent + ' reaches ' + v.toComponent,
    fix: suggestFix(arch, v.fromComponent, v.toComponent),
    confidence: v.confidence,
    focus: dirOf(v.file), symbol: v.fromSymbol,
    detail: v.detail,
  };
}

function policyRow(v) {
  return {
    where: v.path ? v.path + (v.line ? ':' + v.line : '') : '',
    file: v.path, line: v.line,
    what: v.message, fix: '', confidence: v.confidence,
    focus: dirOf(v.path), symbol: '',
    detail: v.evidence.map((e) => e.detail).filter(Boolean).join('; '),
  };
}

/**
 * Build the rule list from the two answers. Either may be null (tool not registered).
 * @returns {{ rules: Rule[], groups: {id, label, rules: Rule[]}[], counts: {pass, warn, fail}, hasPolicy: boolean }}
 * Rule: { id, group, title, headline, text, tone, count, rows, type, sub }
 */
export function buildRules(policy, arch) {
  const rules = [];
  const evaluated = policy ? policy.evaluated.slice() : [];
  // An architecture that is declared but not named in policy: is still shown, marked as not enforced.
  const unenforced = !!(arch && arch.declared && !evaluated.includes('architecture'));
  if (unenforced) evaluated.push('architecture');
  const polBy = (type) => (policy ? policy.violations.filter((v) => v.rule === type) : []);

  for (const type of evaluated) {
    const meta = TYPES[type] || { group: 'other', title: humanize(type), kindLabel: humanize(type), headline: humanize(type), text: 'A rule type this version of Studio has no description for.' };
    const pv = polBy(type);
    if (type === 'architecture' && arch && arch.violations.length) {
      // One entry per architecture rule that has violations; policy severity is the rule's own severity in the check.
      const tone = unenforced ? 'warn' : toneOf(pv.map((v) => v.severity));
      const ids = [...new Set(arch.violations.map((v) => v.ruleId))];
      for (const id of ids) {
        const mine = arch.violations.filter((v) => v.ruleId === id);
        rules.push({
          id, type, group: meta.group, title: humanize(id), kindLabel: meta.kindLabel, headline: humanize(id),
          text: meta.text, tone: tone === 'ok' ? 'warn' : tone, count: mine.length,
          sub: (mine[0].verdict ? humanize(mine[0].verdict) + ' crossing · ' + mine[0].severity + ' severity' : '') + (unenforced ? ' · not in the pull-request check' : ''),
          rows: mine.map((v) => archRow(v, arch)), arch: true,
        });
      }
      continue;
    }
    const rows = pv.map(policyRow);
    const tone = unenforced ? 'ok' : toneOf(pv.map((v) => v.severity));
    rules.push({
      id: type, type, group: meta.group, title: meta.title, kindLabel: meta.kindLabel, headline: meta.headline, text: meta.text,
      tone, count: pv.length, sub: type === 'architecture' && arch && arch.declared ? plural(arch.rulesEvaluated, 'rule') + ' checked, none broken' : '',
      rows, arch: type === 'architecture',
    });
  }

  const rank = { crit: 0, warn: 1, ok: 2 };
  const ordered = rules.map((r, i) => ({ r, i })).sort((a, b) => rank[a.r.tone] - rank[b.r.tone] || a.i - b.i).map((x) => x.r);
  const groups = GROUPS.map((g) => ({ ...g, rules: ordered.filter((r) => r.group === g.id) })).filter((g) => g.rules.length);
  const counts = {
    pass: rules.filter((r) => r.tone === 'ok').length,
    warn: rules.filter((r) => r.tone === 'warn').length,
    fail: rules.filter((r) => r.tone === 'crit').length,
  };
  return { rules: ordered, groups, counts, hasPolicy: evaluated.length > 0 };
}

function plural(n, word) { return n + ' ' + (n === 1 ? word : word + 's'); }

/**
 * Lay out components in one row and place every crossing as an arc: allowed ones above the boxes, forbidden ones below
 * with a count label. Returns plain numbers for the SVG (nothing is drawn here).
 * @returns {{ width: number, height: number, boxes: {name, x, y, w, h, cx}[], arcs: {from, to, count, violation, d, labelX, labelY, tipX, tipY}[] }}
 */
export function layoutLayers(arch) {
  if (!arch || !arch.components.length) return { width: 700, height: 170, boxes: [], arcs: [] };
  const n = arch.components.length;
  const bw = 130; const bh = 52; const top = 56;
  const gap = n > 1 ? Math.max(40, Math.min(110, Math.floor((700 - n * bw) / (n - 1)))) : 0;
  const width = Math.max(700, n * bw + (n - 1) * gap + 20);
  const x0 = Math.round((width - (n * bw + (n - 1) * gap)) / 2);
  const boxes = arch.components.map((c, i) => ({ name: c.name, x: x0 + i * (bw + gap), y: top, w: bw, h: bh, cx: x0 + i * (bw + gap) + bw / 2 }));
  const at = Object.fromEntries(boxes.map((b, i) => [b.name, { b, i }]));
  const arcs = [];
  let height = 170;
  for (const c of arch.crossings) {
    const a = at[c.from]; const b = at[c.to];
    if (!a || !b || a === b) continue;
    const dist = Math.abs(a.i - b.i);
    const dir = b.i > a.i ? 1 : -1;
    if (c.violation) {
      const sx = a.b.cx; const ex = b.b.cx; const y0 = top + bh; const depth = 40 + 22 * dist;
      height = Math.max(height, y0 + depth + 40);
      arcs.push({ ...c, d: `M${sx} ${y0} C${sx} ${y0 + depth * 1.6} ${ex} ${y0 + depth * 1.6} ${ex} ${y0 + 2}`, labelX: (sx + ex) / 2, labelY: y0 + depth * 1.2, tipX: ex, tipY: y0 + 2 });
    } else if (dist === 1) {
      const sx = dir > 0 ? a.b.x + bw : a.b.x; const ex = dir > 0 ? b.b.x : b.b.x + bw;
      const y = top + bh / 2 + (dir > 0 ? -7 : 7);
      arcs.push({ ...c, d: `M${sx} ${y} H${ex + (dir > 0 ? -3 : 3)}`, labelX: (sx + ex) / 2, labelY: y + (dir > 0 ? -6 : 16), tipX: ex, tipY: y });
    } else {
      const sx = a.b.cx; const ex = b.b.cx; const y0 = top; const rise = 24 + 14 * dist;
      arcs.push({ ...c, d: `M${sx} ${y0} C${sx} ${y0 - rise} ${ex} ${y0 - rise} ${ex} ${y0 - 2}`, labelX: (sx + ex) / 2, labelY: y0 - rise * 0.75 - 4, tipX: ex, tipY: y0 - 2 });
    }
  }
  return { width, height, boxes, arcs };
}

/**
 * A SARIF 2.1.0 log of the rules that have violations, so code-scanning tools can show them. Built only from the
 * rows the check returned (rule id, file, line, message, certainty); nothing is added.
 * @param {{rules: any[]}} built buildRules output (or any list of rules with rows)
 * @param {{rules?: any[]}} [opts]
 */
export function toSarif(built, opts = {}) {
  const list = (opts.rules || built.rules || []).filter((r) => r.rows && r.rows.length);
  const level = (tone) => (tone === 'crit' ? 'error' : tone === 'warn' ? 'warning' : 'note');
  return {
    $schema: 'https://json.schemastore.org/sarif-2.1.0.json',
    version: '2.1.0',
    runs: [{
      tool: { driver: { name: 'GraphLume', informationUri: 'https://github.com/graphlume/graphlume', rules: list.map((r) => ({ id: r.id, name: r.title, shortDescription: { text: r.headline || r.title }, fullDescription: { text: r.text || r.title } })) } },
      results: list.flatMap((r) => r.rows.map((row) => ({
        ruleId: r.id,
        level: level(r.tone),
        message: { text: row.what || r.title },
        ...(row.file ? { locations: [{ physicalLocation: { artifactLocation: { uri: row.file }, ...(row.line ? { region: { startLine: row.line } } : {}) } }] } : {}),
        ...(row.confidence ? { properties: { confidence: row.confidence } } : {}),
      }))),
    }],
  };
}
