/* The session cookie alone opens no data: a browser sends it to every port of
   this machine. The login page left a key in localStorage, which only this
   port's pages can read, and every request to this server's API carries it.
   Imported first, so it is in place before any request is made. */
const NAME = 'graphlume.page_key';

export function pageKey() {
  try { return localStorage.getItem(NAME) || ''; } catch { return ''; }
}

const plainFetch = globalThis.fetch.bind(globalThis);

globalThis.fetch = (input, init) => {
  const key = pageKey();
  if (!key || typeof input !== 'string' || new URL(input, location.href).origin !== location.origin) return plainFetch(input, init);
  const headers = new Headers((init && init.headers) || {});
  headers.set('X-GraphLume-Page-Key', key);
  return plainFetch(input, { ...init, headers });
};
