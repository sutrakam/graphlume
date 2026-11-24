// The expected_effect mini-language of the click inventory (plan 2.3, 9.2).
//
// Clauses are separated by ";" and written key=value. The value of a clause is everything after the
// first "=", so routes with a query are fine. Examples:
//
//   route=#/graph?lens=folders; heading=Graph
//   param.lens=functions; selected=true; visible=region:Callers; hidden=region:Folders
//   dialog=Search and commands
//   route=#/symbol/Checkout.Pay; heading=Checkout.Pay; focus=heading
//
// route         hash after the click. The path must equal; every expected query parameter must be present
//               and equal (extra parameters are allowed). Use route-exact= for a full string match.
// heading=      a heading with this accessible name is shown; if the route changed, focus is on it
// focus=        heading (default after a route change) | none | role:name
// param.<k>=    URL query parameter k equals the value
// selected=     aria-selected of the clicked control (true|false)
// pressed=      aria-pressed;  checked= aria-checked / native checked;  current= aria-current
// visible=      role:name that must be visible afterwards
// hidden=       role:name that must be gone afterwards
// dialog=       a dialog with this name is open ("closed" = no dialog)
// stay          the route must not change (default when no route clause is present)
// href=         a link out of the app: its href equals the value; it is not followed
// nohistory     skip the Back/Forward check (for the app's own Back and Forward buttons)
// disabled      the control is shown but disabled (a write while writes are off, a pager at its end): it is
//               asserted visible and disabled, and not clicked
//
// Whole-row forms (rows.cjs rowKind): not-in-product=<reason>, and hidden:<capability>[; why=<text>].

export interface Clause {
  key: string;
  value: string;
}

export interface Effect {
  clauses: Clause[];
  get(key: string): string | undefined;
  all(key: string): string[];
  params(): Array<[string, string]>;
  /** True when the clicked control is expected to change the route. */
  navigates: boolean;
}

export function parseEffect(text: string): Effect {
  const clauses: Clause[] = [];
  for (const part of text.split(';')) {
    const s = part.trim();
    if (!s) continue;
    const i = s.indexOf('=');
    clauses.push(i < 0 ? { key: s, value: '' } : { key: s.slice(0, i).trim(), value: s.slice(i + 1).trim() });
  }
  const known = /^(route|route-exact|heading|focus|selected|pressed|checked|current|visible|hidden|dialog|stay|disabled|nohistory|href|param\..+)$/;
  for (const c of clauses) {
    if (!known.test(c.key)) throw new Error(`unknown expected_effect clause "${c.key}"`);
  }
  return {
    clauses,
    get: (k) => clauses.find((c) => c.key === k)?.value,
    all: (k) => clauses.filter((c) => c.key === k).map((c) => c.value),
    params: () => clauses.filter((c) => c.key.startsWith('param.')).map((c) => [c.key.slice(6), c.value] as [string, string]),
    navigates: clauses.some((c) => c.key === 'route' || c.key === 'route-exact'),
  };
}

/** "role:name" -> pieces; name may be /regex/. */
export function parseRoleName(spec: string): { role: string; name: string | RegExp } {
  const i = spec.indexOf(':');
  if (i < 0) throw new Error(`expected role:name, got "${spec}"`);
  return { role: spec.slice(0, i).trim(), name: toName(spec.slice(i + 1).trim()) };
}

export function toName(s: string): string | RegExp {
  // "/v1/payments/{id}/capture" is a route, not a pattern: only valid regular-expression flags make a /pattern/
  const m = /^\/(.+)\/([dgimsuy]*)$/.exec(s);
  return m ? new RegExp(m[1], m[2]) : s;
}

export function splitHash(hash: string): { path: string; params: Map<string, string> } {
  const h = hash.replace(/^#/, '');
  const q = h.indexOf('?');
  const path = q < 0 ? h : h.slice(0, q);
  const params = new Map<string, string>();
  if (q >= 0) for (const [k, v] of new URLSearchParams(h.slice(q + 1))) params.set(k, v);
  return { path: path || '/', params };
}
