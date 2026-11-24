// Tiny hash-routed app used only to prove the test harness. No inline script or style (CSP safe).
'use strict';

const h = (tag, props, ...kids) => {
  const el = document.createElement(tag);
  for (const [k, v] of Object.entries(props || {})) {
    if (k === 'class') el.className = v;
    else if (v === true) el.setAttribute(k, '');
    else if (v !== false && v != null) el.setAttribute(k, String(v));
  }
  for (const kid of kids.flat()) el.append(kid instanceof Node ? kid : document.createTextNode(String(kid)));
  return el;
};

const main = document.getElementById('main');
const heading = (title, sub) => h('div', { class: 'head' }, h('h1', { class: 'h1', tabindex: '-1' }, title), h('p', { class: 'sub' }, sub));

function overview() {
  const kpi = (label, big, sub) => h('section', { class: 'card kpi' }, h('span', { class: 'sub' }, label), h('span', { class: 'big' }, big), h('span', { class: 'sub' }, sub));
  const row = (title, to) => h('div', { class: 'row-i' }, h('span', { class: 'ell' }, title), h('a', { class: 'btn sm', href: to, 'aria-label': 'Open ' + title }, 'Open'));
  return [
    heading('Overview', 'Everything here describes the self-test index.'),
    h('div', { class: 'grid three' }, kpi('Index', '12,481', 'symbols'), kpi('Certainty', '71%', 'proved by a compiler'), kpi('Needs you', '5', 'things to look at')),
    h('section', { class: 'card' }, h('div', { class: 'card-h' }, h('h2', { class: 'h2' }, 'Needs attention'), h('span', { class: 'chip' }, 'Exact')),
      row('The graph', '#/graph'), row('A very long path that must end in an ellipsis instead of being cut off services/checkout-api/internal/handlers/payments/capture/retry.go', '#/symbol')),
  ];
}

function graph(params) {
  const lens = params.get('lens') === 'functions' ? 'functions' : 'folders';
  const tab = (id, label) => h('a', { role: 'tab', href: '#/graph?lens=' + id, 'aria-selected': String(id === lens) }, label);
  const pinned = sessionStorage.getItem('pinned') === '1';
  const pin = h('button', { class: 'btn', type: 'button', 'aria-pressed': String(pinned) }, 'Pin view');
  pin.addEventListener('click', () => {
    const on = pin.getAttribute('aria-pressed') !== 'true';
    pin.setAttribute('aria-pressed', String(on));
    sessionStorage.setItem('pinned', on ? '1' : '0');
  });
  return [
    heading('Graph', 'How the code fits together.'),
    h('div', { class: 'tabs', role: 'tablist', 'aria-label': 'Lens' }, tab('folders', 'Folders'), tab('functions', 'Functions')),
    h('section', { class: 'card', role: 'region', 'aria-label': lens === 'folders' ? 'Folders view' : 'Functions view' },
      h('div', { class: 'card-h' }, h('h2', { class: 'h2' }, lens === 'folders' ? 'Folders' : 'Functions'), pin),
      h('div', { class: 'row-i' }, h('span', null, lens === 'folders' ? 'services/checkout-api' : 'PaymentService.Capture'))),
  ];
}

function symbol() {
  const body = h('div', { 'data-skeleton': true, class: 'skeleton' });
  const card = h('section', { class: 'card', role: 'region', 'aria-label': 'Callers' }, h('div', { class: 'card-h' }, h('h2', { class: 'h2' }, 'Callers')), body);
  const token = location.hash;
  setTimeout(async () => {
    const res = await fetch('/api/v1/tools/callers', { method: 'POST', headers: { 'content-type': 'application/json' }, body: JSON.stringify({ symbol: 'Checkout.Pay' }) });
    const data = (await res.json()).result;
    if (location.hash !== token) return;
    const table = h('table', { class: 'tbl' },
      h('thead', null, h('tr', null, h('th', null, 'Caller'), h('th', null, 'Where'), h('th', null, 'Certainty'))),
      h('tbody', null, data.callers.map((c) => h('tr', null, h('td', null, c.name), h('td', { class: 'mono' }, c.file + ':' + c.line), h('td', null, c.confidence)))));
    body.replaceWith(table, h('p', { class: 'sub' }, 'Showing ' + data.callers.length + ' of ' + data.total));
  }, 300);
  return [heading('Checkout.Pay', 'A function in services/checkout-api.'), card];
}

const ROUTES = { '/': overview, '/graph': graph, '/symbol': symbol };

function render() {
  const hash = location.hash || '#/';
  const q = hash.indexOf('?');
  const path = (q < 0 ? hash.slice(1) : hash.slice(1, q)) || '/';
  const params = new URLSearchParams(q < 0 ? '' : hash.slice(q + 1));
  const prevPath = main.dataset.path;
  main.replaceChildren(...(ROUTES[path] || overview)(params));
  main.dataset.path = path;
  for (const a of document.querySelectorAll('.rail a')) {
    if (a.getAttribute('href') === '#' + path) a.setAttribute('aria-current', 'page');
    else a.removeAttribute('aria-current');
  }
  document.title = 'Selftest ' + path;
  if (prevPath !== path) main.querySelector('h1').focus();
}
window.addEventListener('hashchange', render);
render();

document.getElementById('back').addEventListener('click', () => history.back());
document.getElementById('fwd').addEventListener('click', () => history.forward());

const overlay = document.getElementById('overlay');
function closeSearch() {
  overlay.replaceChildren();
  document.getElementById('search').focus();
}
document.getElementById('search').addEventListener('click', () => {
  const input = h('input', { type: 'text', 'aria-label': 'Search symbols' });
  const dlg = h('div', { class: 'scrim' }, h('div', { class: 'card dialog', role: 'dialog', 'aria-label': 'Search and commands', 'aria-modal': 'true' }, input));
  overlay.replaceChildren(dlg);
  input.focus();
});
document.addEventListener('keydown', (e) => {
  if (e.key === 'Escape' && overlay.firstChild) closeSearch();
});
