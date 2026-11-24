import { test } from 'node:test';
import assert from 'node:assert/strict';
import { installFakeDom } from './fakedom.js';
installFakeDom();
const { h, cx, frag, mount } = await import('../../../internal/studio/assets/core/h.js');

test('cx joins strings, arrays and objects and drops falsy', () => {
  assert.equal(cx('a', ['b', null, false, 'c'], { d: true, e: false }, undefined, ''), 'a b c d');
});

test('h builds elements with class, attributes and children', () => {
  const el = h('div', { class: ['card', { pad: true, on: false }], id: 'x', role: 'region' }, 'hi ', h('b', null, 'there'), 3);
  assert.equal(el.tagName, 'DIV');
  assert.equal(el.getAttribute('class'), 'card pad');
  assert.equal(el.getAttribute('id'), 'x');
  assert.equal(el.getAttribute('role'), 'region');
  assert.equal(el.textContent, 'hi there3');
});

test('props may be omitted: a node or string in its place is a child', () => {
  const el = h('p', 'plain', h('i', null, '!'));
  assert.equal(el.textContent, 'plain!');
});

test('null, undefined, false and true children are skipped; arrays flatten', () => {
  const el = h('ul', null, null, undefined, false, true, [h('li', null, 'a'), [h('li', null, 'b')]]);
  assert.equal(el.childNodes.length, 2);
});

test('text is never parsed as markup', () => {
  const el = h('span', null, '<img src=x onerror=alert(1)>');
  assert.equal(el.childNodes.length, 1);
  assert.equal(el.childNodes[0].nodeType, 3);
  assert.equal(el.textContent, '<img src=x onerror=alert(1)>');
});

test('html props are refused', () => {
  assert.throws(() => h('div', { innerHTML: '<b>x</b>' }), TypeError);
  assert.throws(() => h('div', { html: '<b>x</b>' }), TypeError);
});

test('style strings are refused (CSP); style objects use setProperty', () => {
  assert.throws(() => h('div', { style: 'color:red' }), TypeError);
  const el = h('div', { style: { '--w': '62%', fontSize: '12px', height: undefined } });
  assert.equal(el.styles['--w'], '62%');
  assert.equal(el.styles['font-size'], '12px');
  assert.ok(!('height' in el.styles));
});

test('aria, data and booleans', () => {
  const el = h('button', { aria: { pressed: true, label: 'Back', hidden: false, busy: null }, data: { tab: 'a' }, disabled: true, hidden: false, type: 'button' });
  assert.equal(el.getAttribute('aria-pressed'), 'true');
  assert.equal(el.getAttribute('aria-label'), 'Back');
  assert.equal(el.getAttribute('aria-hidden'), 'false');
  assert.equal(el.hasAttribute('aria-busy'), false);
  assert.equal(el.getAttribute('data-tab'), 'a');
  assert.equal(el.getAttribute('disabled'), '');
  assert.equal(el.hasAttribute('hidden'), false);
});

test('events: on object and onClick shorthand', () => {
  let n = 0;
  const el = h('button', { on: { click: () => { n += 1; } }, onFocus: () => { n += 10; } });
  el.dispatch('click');
  el.dispatch('focus');
  assert.equal(n, 11);
});

test('svg tags use the SVG namespace; svg: prefix forces it', () => {
  const svg = h('svg', { viewBox: '0 0 24 24', class: 'ic' }, h('path', { d: 'M0 0' }), h('svg:title', null, 'x'));
  assert.equal(svg.namespaceURI, 'http://www.w3.org/2000/svg');
  assert.equal(svg.getAttribute('viewBox'), '0 0 24 24');
  assert.equal(svg.childNodes[0].namespaceURI, 'http://www.w3.org/2000/svg');
  assert.equal(svg.childNodes[1].localName, 'title');
  assert.equal(svg.childNodes[1].namespaceURI, 'http://www.w3.org/2000/svg');
  assert.equal(h('a', { href: '#/x' }).namespaceURI, 'http://www.w3.org/1999/xhtml');
});

test('dangerous URL schemes are refused', () => {
  assert.throws(() => h('a', { href: 'javascript:alert(1)' }), TypeError);
  assert.throws(() => h('a', { href: ' JavaScript:alert(1)' }), TypeError);
  assert.doesNotThrow(() => h('a', { href: '#/graph?lens=folders' }));
});

test('ref receives the finished element; className and tabIndex alias', () => {
  let got;
  const el = h('div', { ref: (e) => { got = e; }, className: 'x', tabIndex: -1 }, 'k');
  assert.equal(got, el);
  assert.equal(el.getAttribute('class'), 'x');
  assert.equal(el.getAttribute('tabindex'), '-1');
});

test('frag and mount', () => {
  const host = h('div', null, 'old');
  mount(host, h('b', null, 'a'), 'b');
  assert.equal(host.textContent, 'ab');
  const f = frag(h('i', null, '1'), h('i', null, '2'));
  const other = h('div', null, f);
  assert.equal(other.childNodes.length, 2);
});
