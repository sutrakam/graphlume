// h(tag, props, ...kids): build DOM nodes from data, never from markup strings.
// Text is always added as a text node, so untrusted strings can never become markup.

const SVG_NS = 'http://www.w3.org/2000/svg';

/** SVG element names that are created in the SVG namespace. `a`, `title` and `style` are
 *  ambiguous with HTML and are not listed: use the `svg:` prefix (for example 'svg:title'). */
const SVG_TAGS = new Set([
  'svg', 'g', 'path', 'circle', 'ellipse', 'rect', 'line', 'polyline', 'polygon', 'text', 'tspan',
  'defs', 'use', 'symbol', 'marker', 'linearGradient', 'radialGradient', 'stop', 'clipPath', 'mask',
  'pattern', 'foreignObject', 'desc',
]);

const BOOLEAN_ATTRS = new Set([
  'disabled', 'hidden', 'checked', 'selected', 'readonly', 'required', 'autofocus', 'inert', 'open',
  'multiple', 'autoplay', 'controls', 'loop', 'muted', 'novalidate',
]);

const ATTR_ALIASES = { className: 'class', htmlFor: 'for', tabIndex: 'tabindex', readOnly: 'readonly', colSpan: 'colspan', rowSpan: 'rowspan', maxLength: 'maxlength' };
const URL_ATTRS = new Set(['href', 'src', 'action', 'formaction', 'xlink:href']);

/** Join class names. Accepts strings, arrays and { name: boolean } objects; ignores falsy values. */
export function cx(...args) {
  const out = [];
  const add = (a) => {
    if (!a) return;
    if (typeof a === 'string') out.push(a);
    else if (Array.isArray(a)) a.forEach(add);
    else if (typeof a === 'object') for (const k of Object.keys(a)) if (a[k]) out.push(k);
  };
  args.forEach(add);
  return out.join(' ');
}

function isProps(p) {
  return p !== null && typeof p === 'object' && !Array.isArray(p) && typeof p.nodeType !== 'number';
}

function appendKids(parent, kids) {
  for (const k of kids) {
    if (k === null || k === undefined || k === false || k === true) continue;
    if (Array.isArray(k)) appendKids(parent, k);
    else if (typeof k === 'object' && typeof k.nodeType === 'number') parent.appendChild(k);
    else parent.appendChild(document.createTextNode(String(k)));
  }
}

function kebab(s) {
  return s.startsWith('--') ? s : s.replace(/[A-Z]/g, (m) => '-' + m.toLowerCase());
}

function setProp(el, key, val) {
  if (val === null || val === undefined) return;
  if (key === 'html' || /^(inner|outer)html$/i.test(key)) throw new TypeError('h(): HTML strings are not allowed; build nodes instead');
  switch (key) {
    case 'class': case 'className': {
      const s = cx(val);
      if (s) el.setAttribute('class', s);
      return;
    }
    case 'style':
      if (typeof val === 'string') throw new TypeError('h(): style strings are blocked by the CSP; pass an object');
      for (const k of Object.keys(val)) if (val[k] !== null && val[k] !== undefined) el.style.setProperty(kebab(k), String(val[k]));
      return;
    case 'on':
      for (const k of Object.keys(val)) if (val[k]) el.addEventListener(k, val[k]);
      return;
    case 'aria':
      for (const k of Object.keys(val)) {
        const v = val[k];
        if (v === null || v === undefined) continue;
        el.setAttribute('aria-' + k, v === true ? 'true' : v === false ? 'false' : String(v));
      }
      return;
    case 'data':
      for (const k of Object.keys(val)) if (val[k] !== null && val[k] !== undefined && val[k] !== false) el.setAttribute('data-' + kebab(k), String(val[k]));
      return;
    case 'attrs':
      for (const k of Object.keys(val)) setProp(el, k, val[k]);
      return;
    case 'ref':
      return; // handled by the caller after the element is complete
    case 'text':
      el.textContent = String(val);
      return;
    case 'value':
      if ('value' in el || el.tagName === 'INPUT') { el.value = String(val); return; }
      el.setAttribute('value', String(val));
      return;
  }
  if (/^on[A-Z]/.test(key)) {
    if (typeof val === 'function') el.addEventListener(key.slice(2).toLowerCase(), val);
    return;
  }
  const name = ATTR_ALIASES[key] || key;
  if (BOOLEAN_ATTRS.has(name)) { if (val) el.setAttribute(name, ''); return; }
  if (val === false) return;
  if (URL_ATTRS.has(name) && (/^\s*(javascript|vbscript):/i.test(String(val)) || (name !== 'src' && /^\s*data:/i.test(String(val))))) {
    throw new TypeError('h(): blocked URL scheme in ' + name);
  }
  el.setAttribute(name, val === true ? '' : String(val));
}

/**
 * Create an element.
 * @param {string} tag HTML or SVG tag name ('svg:title' forces the SVG namespace)
 * @param {object|null} [props] class, style (object), on, aria, data, attrs, ref, text, or any attribute
 * @param {...any} kids nodes, strings, numbers, arrays; null/false are skipped
 * @returns {Element}
 */
export function h(tag, props, ...kids) {
  if (props !== null && props !== undefined && !isProps(props)) { kids.unshift(props); props = null; }
  let ns = null;
  let name = tag;
  if (tag.startsWith('svg:')) { ns = SVG_NS; name = tag.slice(4); } else if (SVG_TAGS.has(tag)) ns = SVG_NS;
  const el = ns ? document.createElementNS(ns, name) : document.createElement(name);
  if (props) {
    for (const key of Object.keys(props)) setProp(el, key, props[key]);
  }
  appendKids(el, kids);
  if (props && typeof props.ref === 'function') props.ref(el);
  return el;
}

/** A document fragment holding the given children. */
export function frag(...kids) {
  const f = document.createDocumentFragment();
  appendKids(f, kids);
  return f;
}

/** Replace all children of `el` with `kids`. */
export function mount(el, ...kids) {
  while (el.firstChild) el.removeChild(el.firstChild);
  appendKids(el, kids);
  return el;
}

/** Remove all children. */
export function clear(el) { return mount(el); }

export { SVG_NS };
