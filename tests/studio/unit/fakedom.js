// A tiny DOM, just enough for core/h.js, so the helpers can be unit tested with node --test.
export class FakeNode {
  constructor() { this.childNodes = []; this.parentNode = null; }
  get firstChild() { return this.childNodes[0] || null; }
  appendChild(n) {
    if (n.nodeType === 11) { for (const c of [...n.childNodes]) this.appendChild(c); return n; }
    if (n.parentNode) n.parentNode.removeChild(n);
    n.parentNode = this; this.childNodes.push(n); return n;
  }
  removeChild(n) { const i = this.childNodes.indexOf(n); if (i >= 0) this.childNodes.splice(i, 1); n.parentNode = null; return n; }
}
export class FakeText extends FakeNode {
  constructor(t) { super(); this.nodeType = 3; this.data = t; }
  get textContent() { return this.data; }
}
export class FakeFragment extends FakeNode {
  constructor() { super(); this.nodeType = 11; }
}
export class FakeElement extends FakeNode {
  constructor(tag, ns) {
    super();
    this.nodeType = 1; this.tagName = ns ? tag : tag.toUpperCase(); this.localName = tag; this.namespaceURI = ns || 'http://www.w3.org/1999/xhtml';
    this.attrs = new Map(); this.listeners = {}; this.styles = {};
    this.style = { setProperty: (k, v) => { this.styles[k] = v; } };
  }
  setAttribute(k, v) { this.attrs.set(k, String(v)); }
  getAttribute(k) { return this.attrs.has(k) ? this.attrs.get(k) : null; }
  hasAttribute(k) { return this.attrs.has(k); }
  addEventListener(t, fn) { (this.listeners[t] ||= []).push(fn); }
  dispatch(t, ev = {}) { for (const fn of this.listeners[t] || []) fn(ev); }
  get textContent() { return this.childNodes.map((c) => c.textContent).join(''); }
  set textContent(v) { this.childNodes = []; this.appendChild(new FakeText(String(v))); }
}

export function installFakeDom() {
  globalThis.document = {
    createElement: (t) => new FakeElement(t),
    createElementNS: (ns, t) => new FakeElement(t, ns),
    createTextNode: (t) => new FakeText(t),
    createDocumentFragment: () => new FakeFragment(),
  };
}
