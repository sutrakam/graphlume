// Hash router. The URL is the source of truth for anything a person would share or return to:
//   #/graph?lens=folders&focus=services/checkout-api
// Back and Forward reproduce a view exactly because every view change is a history entry
// (or an explicit replace). Parsing and matching are pure functions so they can be unit tested.

function safeDecode(s) {
  try { return decodeURIComponent(s); } catch { return s; }
}

/** Parse "a=1&b=2&b=3" into { a: '1', b: ['2', '3'] }. '+' is read as a space. */
export function parseQuery(str) {
  const out = {};
  if (!str) return out;
  for (const part of str.split('&')) {
    if (!part) continue;
    const eq = part.indexOf('=');
    const k = safeDecode((eq < 0 ? part : part.slice(0, eq)).replace(/\+/g, ' '));
    const v = eq < 0 ? '' : safeDecode(part.slice(eq + 1).replace(/\+/g, ' '));
    if (!k) continue;
    if (Object.prototype.hasOwnProperty.call(out, k)) out[k] = [].concat(out[k], v);
    else out[k] = v;
  }
  return out;
}

function encodeValue(v) {
  // keep path-like and list-like values readable in the address bar
  return encodeURIComponent(v).replace(/%2F/g, '/').replace(/%3A/g, ':').replace(/%2C/g, ',').replace(/%40/g, '@');
}

/** Inverse of parseQuery. null, undefined and '' values are omitted; arrays repeat the key. */
export function formatQuery(query) {
  if (!query) return '';
  const parts = [];
  for (const k of Object.keys(query)) {
    const v = query[k];
    if (v === null || v === undefined || v === '' || v === false) continue;
    for (const one of [].concat(v)) {
      if (one === null || one === undefined) continue;
      parts.push(encodeURIComponent(k) + '=' + encodeValue(one === true ? '1' : String(one)));
    }
  }
  return parts.join('&');
}

/**
 * Parse a location hash.
 * '#/symbol/A%2FB?x=1' -> { path: '/symbol/A%2FB', segments: ['symbol', 'A/B'], query: { x: '1' } }
 * @param {string} hash
 */
export function parseHash(hash) {
  let s = String(hash || '');
  if (s.startsWith('#')) s = s.slice(1);
  const q = s.indexOf('?');
  const pathPart = q < 0 ? s : s.slice(0, q);
  const queryPart = q < 0 ? '' : s.slice(q + 1);
  const raw = pathPart.split('/').filter(Boolean);
  return {
    path: '/' + raw.join('/'),
    segments: raw.map(safeDecode),
    query: parseQuery(queryPart),
  };
}

/**
 * Build a hash. `path` is '/graph' or ['symbol', 'A/B'] (array segments are encoded).
 * @param {string|string[]} path
 * @param {Record<string, any>} [query]
 */
export function formatHash(path, query) {
  let p;
  if (Array.isArray(path)) p = '/' + path.map((s) => encodeURIComponent(String(s))).join('/');
  else p = String(path || '/').startsWith('/') ? String(path || '/') : '/' + path;
  const q = formatQuery(query);
  return '#' + p + (q ? '?' + q : '');
}

/**
 * Compile a route pattern: '/symbol/:name', '/deps/:tab?', '/files/*rest'.
 * @param {string} pattern
 */
export function compileRoute(pattern) {
  const parts = pattern.split('/').filter(Boolean).map((p) => {
    if (p.startsWith('*')) return { kind: 'splat', name: p.slice(1) || 'rest' };
    if (p.startsWith(':')) {
      const optional = p.endsWith('?');
      return { kind: 'param', name: p.slice(1, optional ? -1 : undefined), optional };
    }
    return { kind: 'lit', value: p };
  });
  return { pattern, parts };
}

/** Match decoded segments against a compiled route. Returns params or null. */
export function matchSegments(compiled, segments) {
  const params = {};
  let i = 0;
  for (const part of compiled.parts) {
    if (part.kind === 'splat') {
      params[part.name] = segments.slice(i).join('/');
      return params;
    }
    if (part.kind === 'lit') {
      if (segments[i] !== part.value) return null;
      i++;
    } else if (i < segments.length) {
      params[part.name] = segments[i++];
    } else if (!part.optional) {
      return null;
    }
  }
  return i === segments.length ? params : null;
}

/**
 * Find the first route in `routes` whose `path` pattern matches.
 * @param {{path: string}[]} routes
 * @param {string[]} segments
 * @returns {{route: object, params: Record<string,string>} | null}
 */
export function matchRoute(routes, segments) {
  for (const route of routes) {
    const params = matchSegments(route._c || compileRoute(route.path), segments);
    if (params) return { route, params };
  }
  return null;
}

/**
 * Create a router. `env` is injectable for tests: { window }.
 * Events passed to listeners:
 *   { path, segments, query, route, params, key, prev, pathChanged, type }
 * where type is 'initial' | 'push' | 'replace' | 'traverse' and pathChanged is false when only
 * the query changed (same route, same params).
 */
export function createRouter(env = {}) {
  const win = () => env.window || globalThis.window;
  let routes = [];
  let notFound = { name: 'not-found', path: '/*rest', title: 'Not found' };
  const listeners = new Set();
  let current = null;
  let idx = 0;
  let max = 0;
  let started = false;

  function resolve() {
    const parsed = parseHash(win().location.hash);
    const m = matchRoute(routes, parsed.segments) || { route: notFound, params: { rest: parsed.segments.join('/') } };
    const key = m.route.name + '|' + JSON.stringify(m.params);
    return { ...parsed, route: m.route, params: m.params, key };
  }

  function emit(type) {
    const next = resolve();
    const prev = current;
    current = next;
    const ev = { ...next, prev, pathChanged: !prev || prev.key !== next.key, type };
    for (const fn of [...listeners]) fn(ev);
  }

  function onHashChange() {
    const st = win().history.state;
    if (st && typeof st.i === 'number') {
      idx = st.i;
      emit('traverse');
    } else {
      idx += 1;
      max = idx;
      win().history.replaceState({ i: idx }, '');
      emit('push');
    }
  }

  const api = {
    /** Register the route table. Order matters: first match wins. */
    register(table, opts = {}) {
      routes = table.map((r) => ({ ...r, _c: compileRoute(r.path) }));
      if (opts.notFound) notFound = opts.notFound;
      return api;
    },
    /** Begin listening and emit the initial navigation. */
    start() {
      if (started) return api;
      started = true;
      const st = win().history.state;
      idx = st && typeof st.i === 'number' ? st.i : 0;
      if (!(st && typeof st.i === 'number')) win().history.replaceState({ i: 0 }, '');
      max = idx;
      win().addEventListener('hashchange', onHashChange);
      emit('initial');
      return api;
    },
    stop() {
      if (started) win().removeEventListener('hashchange', onHashChange);
      started = false;
    },
    subscribe(fn) { listeners.add(fn); return () => listeners.delete(fn); },
    current() { return current || resolve(); },
    href(path, query) { return formatHash(path, query); },
    /** Go to a route. push by default, { replace: true } rewrites the current entry. */
    navigate(path, query, opts = {}) {
      const next = formatHash(path, query);
      if (next === (win().location.hash || '#/')) return;
      if (opts.replace) {
        win().history.replaceState({ i: idx }, '', next);
        emit('replace');
      } else {
        win().location.hash = next;
      }
    },
    /**
     * Merge `partial` into the current query on the same path. null, undefined or '' removes a key.
     * Pushes a history entry unless { replace: true } (use replace for typing and other noise).
     */
    setQuery(partial, opts = {}) {
      const cur = api.current();
      const merged = { ...cur.query };
      for (const k of Object.keys(partial)) {
        if (partial[k] === null || partial[k] === undefined || partial[k] === '') delete merged[k];
        else merged[k] = partial[k];
      }
      api.navigate(cur.path, merged, opts);
    },
    back() { win().history.back(); },
    forward() { win().history.forward(); },
    canGoBack() { return idx > 0; },
    canGoForward() { return idx < max; },
  };
  return api;
}

/** The application router. app.js registers the route table on it. */
export const router = createRouter();
