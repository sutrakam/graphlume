// Turn a `search` tool answer into palette groups. Tolerant of shape: the tool may answer an array or
// { results | matches | symbols: [...] } with name/title, kind, file/path, line, route fields.
import { fileLine } from './format.js';

const KIND = { function: 'fn', func: 'fn', method: 'fn', fn: 'fn', route: 'rt', endpoint: 'rt', table: 'db', type: 'T', struct: 'T', class: 'T', interface: 'T', event: 'ev', topic: 'ev' };

/** @returns {{kind?: string, icon?: string, title: string, sub?: string, group: string, href?: string}[]} */
export function parseSearch(data) {
  const list = Array.isArray(data) ? data : (data && (data.results || data.matches || data.symbols)) || [];
  const out = [];
  for (const r of list) {
    if (!r || typeof r !== 'object') continue;
    const title = r.name || r.symbol || r.title || r.path || r.file;
    if (!title) continue;
    const k = String(r.kind || r.type || '').toLowerCase();
    const kind = KIND[k];
    const file = r.file || r.path;
    const sub = r.route || r.description || (file && file !== title ? fileLine(file, r.line) : undefined);
    const group = kind === 'rt' ? 'Routes' : kind === 'db' ? 'Tables' : kind ? 'Symbols' : 'Files';
    out.push({ kind, icon: kind ? undefined : 'box', title: String(title), sub, group, href: kind ? '#/symbol/' + encodeURIComponent(String(title)) : undefined, file, line: r.line });
  }
  return out;
}

/** Group parsed results in the order Symbols, Routes, Tables, Files. */
export function groupResults(items) {
  const order = ['Symbols', 'Routes', 'Tables', 'Files'];
  return order.map((label) => ({ id: label.toLowerCase(), label, items: items.filter((i) => i.group === label).map((i, n) => ({ ...i, id: label + ':' + n + ':' + i.title })) })).filter((g) => g.items.length);
}
