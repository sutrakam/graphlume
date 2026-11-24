// Settings and Setup: the languages of the project and what proved their links, from `graph` (run_language_stats and edges)
// and `coverage`. Pure functions, unit-tested in tests/studio/unit/settings.test.js.
import { parseTable, languageProof, parseCoverage } from '../overview/parse.js';

const num = (s) => Number(String(s).replace(/,/g, '')) || 0;

/** `SELECT language, files, definitions, relationships FROM run_language_stats` -> [{ language, files, definitions, relationships }] */
export function parseLanguageStats(text) {
  return parseTable(text).filter((r) => r.language).map((r) => ({ language: r.language, files: num(r.files), definitions: num(r.definitions), relationships: num(r.relationships) }));
}

/**
 * One row per language the index knows code of: files, definitions, and how much of it a compiler read.
 * `stats` from run_language_stats, `coverage` from parseCoverage, `proof` from languageProof (Map, or null when it could not be
 * read; used only when the coverage answer has no per-language table). A language is listed when it has definitions, links or
 * a compiler tool.
 *
 * tier: 'compiler' when a compiler read every file of the language that holds a definition; 'partial' when it read some
 * (share says how much); 'parsed' when none; 'unknown' when what a compiler read could not be counted. Only 'compiler' is
 * graded Exact: a language a compiler read in one file of two hundred is not an exact language. `compiler` is tier === 'compiler'.
 * `proofKnown` is false when the tier is unknown.
 * @returns {{id: string, name: string, files: number, definitions: number, tools: string[], tier: string, share: number|null,
 *   checkedFiles: number, codeFiles: number, compiler: boolean, partial: boolean, grade: string|null, proofKnown: boolean}[]}
 */
export function languageRows({ stats, proof, coverage }, nameOf = (x) => x) {
  const tiers = coverage && Array.isArray(coverage.tiers) ? new Map(coverage.tiers.map((t) => [t.id, t])) : null;
  const row = (id, files, definitions) => {
    const k = String(id).toLowerCase();
    let tier = 'unknown'; let share = null; let checked = 0; let codeFiles = files; let tools = [];
    if (tiers) {
      const t = tiers.get(k);
      if (t) {
        tier = t.tier; checked = t.compilerFiles; codeFiles = t.files || files;
        share = t.tier === 'unknown' ? null : t.share;
        if (t.tool) tools = [toolLabel(t.tool)];
      } else tier = 'parsed'; // the coverage table lists every language with definitions; one it leaves out has none to check
    } else if (proof) {
      const p = proof.get(k);
      if (!p) { tier = 'parsed'; share = 0; } else {
        tools = p.tools;
        checked = p.files;
        // compiler_coverage counts every file the indexer read, definitions or not: a share at or over the whole is "all"
        share = files && p.files ? Math.min(1, p.files / files) : null;
        tier = share === null ? 'partial' : share >= 1 ? 'compiler' : 'partial';
      }
    }
    return {
      id, name: nameOf(id), files, definitions, tools, tier, share, checkedFiles: checked, codeFiles,
      compiler: tier === 'compiler', partial: tier === 'partial', grade: tier === 'compiler' ? 'exact' : null, proofKnown: tier !== 'unknown',
    };
  };
  const rows = [];
  for (const s of stats || []) {
    const k = s.language.toLowerCase();
    const t = tiers ? tiers.get(k) : undefined;
    const p = proof ? proof.get(k) : undefined;
    if (!s.definitions && !s.relationships && !(t && t.compilerFiles) && !p) continue;
    rows.push(row(s.language, s.files, s.definitions));
  }
  if (!stats && coverage) {
    if (tiers) for (const t of tiers.values()) rows.push(row(t.id, t.files, t.definitions));
    else for (const c of coverage.languages) rows.push(row(c.name, c.files, c.definitions));
  }
  return rows.sort((a, b) => b.files - a.files || a.name.localeCompare(b.name));
}

/** 'go/types' -> 'Go type checker (built in)'; an indexer's own name otherwise. */
export function toolLabel(tool) {
  return /^go\/types/.test(String(tool)) ? 'Go type checker (built in)' : String(tool || '');
}

/** How much of a language a compiler read, in words: "every file", "4,995 of 5,376 files (93%)", "no file". */
export function shareText(r) {
  if (r.tier === 'compiler') return 'every file';
  if (r.tier === 'parsed') return 'no file';
  if (r.tier === 'unknown') return 'not known';
  if (r.share === null) return 'some files';
  const pct = r.share > 0 && r.share < 0.01 ? 'under 1%' : r.share > 0.99 && r.share < 1 ? 'over 99%' : Math.round(r.share * 100) + '%';
  return r.checkedFiles.toLocaleString('en-US') + ' of ' + r.codeFiles.toLocaleString('en-US') + ' files (' + pct + ')';
}

/** The short share for a chip: "93%", "<1%", ">99%". */
export function shortShare(r) {
  if (r.share === null) return '';
  if (r.share > 0 && r.share < 0.01) return '<1%';
  if (r.share > 0.99 && r.share < 1) return '>99%';
  return Math.round(r.share * 100) + '%';
}

export { languageProof, parseCoverage };
