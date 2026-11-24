// Parsers for Dependencies and security. Pure functions, no DOM.
//
// Inputs are the `result` of read-only tools whose answers equal the CLI's --json output:
//   deps   { dependencies: [{ Name, Ecosystem, Version, Scope, Manifest, Line, Indirect, Importers }] }
//   vulns  unchecked: { checked: false, declared_dependencies, how_to_obtain_advisories: [...] }
//          checked:   { summary, findings: [...], not_affected, advisories, coverage, caveats }
//   sbom   a CycloneDX 1.5 document (the licence mix is read from components[].licenses when present)
// Nothing is invented: a figure is read from an answer or counted in one.

const arr = (v) => (Array.isArray(v) ? v : []);
const str = (v) => (typeof v === 'string' ? v : '');
const num = (v) => (Number.isFinite(Number(v)) ? Number(v) : 0);

/** @param {any} data the `result` of the deps tool */
export function parseDeps(data) {
  const packages = arr(data && data.dependencies).map((d, i) => ({
    key: String(d.SymbolID ?? i) + ':' + str(d.Manifest) + ':' + str(d.Name),
    name: str(d.Name), ecosystem: str(d.Ecosystem), version: str(d.Version), scope: str(d.Scope),
    manifest: str(d.Manifest), line: num(d.Line), indirect: d.Indirect === true, importers: num(d.Importers),
  }));
  return { packages };
}

/** Counts for the tiles on the Packages tab. */
export function summarizeDeps(packages) {
  return {
    declared: packages.length,
    runtime: packages.filter((p) => p.scope === 'runtime').length,
    dev: packages.filter((p) => p.scope !== 'runtime').length,
    imported: packages.filter((p) => p.importers > 0).length,
    notImported: packages.filter((p) => p.importers === 0).length,
    ecosystems: [...new Set(packages.map((p) => p.ecosystem))].sort(),
  };
}

/** Name and version without the manifest's path, for a table sub line: 'v0.17.0 · services/checkout-api/go.mod:8'. */
export function packageSub(p) { return [p.version, p.manifest ? p.manifest + (p.line ? ':' + p.line : '') : ''].filter(Boolean).join(' · '); }

// ---------------------------------------------------------------- vulns

const REACH = {
  referenced: { label: 'Yes · symbol used', tone: 'crit', rank: 3, text: 'A file that imports the package also uses a symbol the advisory names.' },
  imported_symbol_use_unknown: { label: 'Imported', tone: 'warn', rank: 2, text: 'The package is imported; the index could not tell whether the affected code is used. This is not a clearance.' },
  import_use_unknown: { label: 'Not known', tone: '', rank: 2, text: 'No import matched, but in this ecosystem a package name does not determine its import path, so that shows nothing.' },
  not_imported: { label: 'Not imported', tone: 'ok', rank: 1, text: 'No indexed file imports the package.' },
};

export function reachWord(state) { return REACH[state] || { label: 'Not known', tone: '', rank: 0, text: '' }; }

/** Severity as a word for a chip. OSV severity may be a label or a CVSS vector: a vector is shown as 'Rated', its text in a title. */
export function severityWord(sev) {
  const s = str(sev).trim();
  if (!s) return { label: 'Unrated', tone: '', title: '' };
  const m = /\b(critical|high|moderate|medium|low)\b/i.exec(s);
  if (!m) return { label: 'Rated', tone: '', title: s };
  const w = m[1].toLowerCase();
  const label = w === 'moderate' ? 'Medium' : w[0].toUpperCase() + w.slice(1);
  return { label, tone: w === 'critical' ? 'crit' : w === 'high' ? 'warn' : '', title: s };
}

/** @param {any} data the `result` of the vulns tool */
export function parseVulns(data) {
  if (!data || typeof data !== 'object') return null;
  if (data.checked === false || (!data.summary && !Array.isArray(data.findings))) {
    return { checked: false, declared: num(data.declared_dependencies), how: arr(data.how_to_obtain_advisories).map(str) };
  }
  const s = data.summary || {};
  const findings = arr(data.findings).map((f, i) => {
    const p = f.package || {};
    const r = f.reachability || {};
    return {
      key: str(f.advisory) + '|' + str(p.name) + '|' + str(p.manifest) + '|' + i,
      id: str(f.advisory), aliases: arr(f.aliases).map(str), summary: str(f.summary), severity: str(f.severity), source: str(f.advisory_file),
      package: { name: str(p.name), version: str(p.version), ecosystem: str(p.ecosystem), manifest: str(p.manifest), line: num(p.line), scope: str(p.scope) },
      status: str(f.status), reason: str(f.reason), fixedIn: arr(f.fixed_in).map(str),
      reach: {
        state: str(r.state), detail: str(r.detail), mapping: str(r.import_mapping),
        files: arr(r.importing_files).map((x) => ({ file: str(x.file), line: num(x.line), path: str(x.import), via: str(x.via) })),
        count: num(r.importing_file_count),
        symbols: arr(r.advisory_symbols).map(str),
        refs: arr(r.symbol_references).map((x) => ({ symbol: str(x.symbol), file: str(x.file), line: num(x.line), evidence: str(x.evidence) })),
      },
    };
  });
  return {
    checked: true,
    summary: {
      dependencies: num(s.dependencies), advisories: num(s.advisories), affected: num(s.affected), couldNotCompare: num(s.could_not_compare), notAffected: num(s.not_affected),
      referenced: num(s.referenced), imported: num(s.imported_symbol_use_unknown), notImported: num(s.not_imported), unknownUse: num(s.import_use_unknown),
      naming: num(s.advisories_naming_no_declared_dependency),
    },
    findings,
    caveats: arr(data.caveats).map(str),
    files: data.advisories ? num(data.advisories.files_read) : 0,
  };
}

/** Sort findings: 'reach' keeps the tool's own order (affected first, then closest to proven use); 'name' sorts by package. */
export function sortFindings(findings, how) {
  const list = findings.slice();
  if (how === 'name') list.sort((a, b) => a.package.name.localeCompare(b.package.name) || a.id.localeCompare(b.id));
  return list;
}

// ---------------------------------------------------------------- licences (from a CycloneDX SBOM)

const PERMISSIVE = /^(MIT|MIT-0|Apache-2\.0|BSD-[0-9]-Clause.*|0BSD|ISC|Unlicense|CC0-1\.0|Zlib|BlueOak-1\.0\.0|Python-2\.0|PSF-2\.0|X11|WTFPL)$/i;
const WEAK = /^(LGPL-.*|MPL-.*|EPL-.*|CDDL-.*|CC-BY-SA-.*|OSL-.*)$/i;
const STRONG = /^(GPL-.*|AGPL-.*|SSPL-.*|EUPL-.*|CPAL-.*)$/i;

/** 'MIT' -> 'permissive'; LGPL, MPL -> 'weak'; GPL, AGPL -> 'strong'; anything else -> 'unknown'. Expressions use their strictest part. */
export function licenceFamily(id) {
  const parts = str(id).replace(/[()]/g, ' ').split(/\s+(?:AND|OR|WITH)\s+/i).map((s) => s.trim()).filter(Boolean);
  if (!parts.length) return 'none';
  const fam = parts.map((p) => (STRONG.test(p) ? 'strong' : WEAK.test(p) ? 'weak' : PERMISSIVE.test(p) ? 'permissive' : 'unknown'));
  for (const f of ['strong', 'weak', 'unknown']) if (fam.includes(f)) return f;
  return 'permissive';
}

/** The tool's licence category -> this screen's family: permissive, weak, strong, unknown (another licence), none (no licence found). */
export function familyOf(category, licence) {
  const c = str(category).toLowerCase().replace(/[\s_-]+/g, ' ').trim();
  if (c === 'permissive') return 'permissive';
  if (c === 'weak copyleft') return 'weak';
  if (c === 'strong copyleft') return 'strong';
  if (c === 'other') return 'unknown';
  if (c === 'unknown') return licence ? licenceFamily(licence) : 'none';
  return licence ? licenceFamily(licence) : 'none'; // an older server sends no category: classify the SPDX id here
}

/** Where a licence was read: 'declared-metadata' -> 'Package metadata', 'license-file' -> 'Licence file', 'first-party' -> 'This repository'. */
export function sourceWord(source) {
  return { 'declared-metadata': 'Package metadata', 'license-file': 'Licence file', 'first-party': 'This repository' }[str(source)] || '';
}

/**
 * Whole-number percentages of counts that add up to exactly 100, by the largest-remainder method: each share is
 * rounded down, then the points left over go to the shares with the largest remainders (ties to the larger count,
 * then the earlier key). Rounding each share on its own can show 91 + 1 + 9 = 101.
 * @param {Record<string, number>} counts
 * @returns {Record<string, number>}
 */
export function shares(counts) {
  const keys = Object.keys(counts).filter((k) => num(counts[k]) > 0);
  const total = keys.reduce((n, k) => n + num(counts[k]), 0);
  const out = {};
  if (!total) return out;
  const raw = keys.map((k, i) => { const exact = (num(counts[k]) * 100) / total; return { k, i, n: num(counts[k]), floor: Math.floor(exact), rest: exact - Math.floor(exact) }; });
  let left = 100 - raw.reduce((n, r) => n + r.floor, 0);
  raw.slice().sort((a, b) => b.rest - a.rest || b.n - a.n || a.i - b.i).forEach((r) => { if (left > 0 && r.rest > 0) { r.floor += 1; left -= 1; } });
  raw.forEach((r) => { out[r.k] = r.floor; });
  return out;
}

/** The evidence for one licence row, as label/value pairs for the evidence card. Nothing empty is listed. */
export function licenceEvidence(r) {
  const known = !!r.licence;
  return [
    ['Licence', known ? r.licence : 'Unknown'],
    ['Read from', sourceWord(r.source) || (known ? r.source : 'Not found')],
    ['File', r.path],
    ['Confidence', r.grade ? r.grade[0].toUpperCase() + r.grade.slice(1) : ''],
    ['Declared as', r.declared && r.declared !== r.licence ? r.declared : ''],
    ['Why unknown', known ? '' : r.reason],
    ['Declared in', r.manifest ? r.manifest + (r.line ? ':' + r.line : '') : ''],
  ].filter(([, v]) => v);
}

const GRADES = ['exact', 'high', 'medium', 'low'];

/**
 * @param {any} data the `result` of the licenses tool:
 *   { licenses_read, note, total, by_ecosystem, summary: { by_category, by_source, by_confidence },
 *     dependencies: [{ name, version, ecosystem, scope, direct, license (SPDX or 'unknown'), source, path, confidence, category, declared, reason, manifest, line }] }
 * A row whose licence was not found says why (reason). Counts come from the tool's summary when it sends one.
 */
export function parseLicences(data) {
  if (!data || typeof data !== 'object') return null;
  const rows = arr(data.dependencies).map((d, i) => {
    const lic = str(d.license);
    const known = !!lic && lic.toLowerCase() !== 'unknown';
    const conf = str(d.confidence).toLowerCase();
    return {
      key: String(i) + ':' + str(d.manifest) + ':' + str(d.name), name: str(d.name), version: str(d.version), ecosystem: str(d.ecosystem), scope: str(d.scope),
      direct: d.direct === true, manifest: str(d.manifest), line: num(d.line), licence: known ? lic : '', family: known ? familyOf(d.category, lic) : 'none',
      source: str(d.source), path: str(d.path), grade: known && GRADES.includes(conf) ? conf : '', declared: str(d.declared), reason: known ? '' : str(d.reason),
    };
  });
  const count = (f) => rows.filter((r) => r.family === f).length;
  const sum = data.summary && typeof data.summary === 'object' ? data.summary : null;
  const cat = sum && sum.by_category && typeof sum.by_category === 'object' ? sum.by_category : null;
  const families = cat
    ? { permissive: num(cat.permissive), weak: num(cat.weak_copyleft), strong: num(cat.strong_copyleft), unknown: num(cat.other), none: num(cat.unknown) }
    : { permissive: count('permissive'), weak: count('weak'), strong: count('strong'), unknown: count('unknown'), none: count('none') };
  const entries = (o) => Object.entries(o && typeof o === 'object' ? o : {}).map(([k, v]) => ({ key: k, count: num(v) }));
  return {
    read: data.licenses_read === true, note: str(data.note), total: Number.isFinite(Number(data.total)) ? num(data.total) : rows.length,
    byEcosystem: Object.entries(data.by_ecosystem || {}).map(([k, v]) => ({ ecosystem: k, count: num(v) })).sort((a, b) => a.ecosystem.localeCompare(b.ecosystem)),
    rows, withLicence: rows.filter((r) => r.licence).length, families,
    bySource: sum ? entries(sum.by_source).filter((e) => e.count > 0) : [],
    byConfidence: sum ? entries(sum.by_confidence).filter((e) => e.count > 0).sort((a, b) => GRADES.indexOf(a.key) - GRADES.indexOf(b.key)) : [],
  };
}

/** Download file name for an SBOM answer. */
export const SBOM_FILE = 'sbom.cdx.json';

/** The text to save for an sbom answer: the document itself, formatted. */
export function sbomText(answer) {
  if (answer && answer.result && typeof answer.result === 'object') return JSON.stringify(answer.result, null, 2) + '\n';
  return String((answer && answer.text) || '');
}
