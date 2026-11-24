// Save text as a file in the browser (a Blob URL on a temporary <a download>). Nothing is written on the server.
import { h } from './h.js';

/** @param {string} name file name @param {string} text contents @param {string} [mime] */
export function downloadText(name, text, mime = 'text/plain') {
  const url = URL.createObjectURL(new Blob([text], { type: mime + ';charset=utf-8' }));
  const a = h('a', { href: url, download: name, hidden: true });
  document.body.appendChild(a);
  a.click();
  a.remove();
  setTimeout(() => URL.revokeObjectURL(url), 1000);
}
