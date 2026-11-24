// Tiny static file server on 127.0.0.1 used by the self-test and by the mock baseline renderer.
// Read-only, no directory listing, no path escape.

import * as fs from 'fs';
import * as http from 'http';
import * as net from 'net';
import * as path from 'path';

const TYPES: Record<string, string> = {
  '.html': 'text/html; charset=utf-8',
  '.css': 'text/css; charset=utf-8',
  '.js': 'text/javascript; charset=utf-8',
  '.mjs': 'text/javascript; charset=utf-8',
  '.json': 'application/json; charset=utf-8',
  '.svg': 'image/svg+xml',
  '.png': 'image/png',
  '.woff2': 'font/woff2',
  '.csv': 'text/csv; charset=utf-8',
};

export interface StaticServer {
  baseURL: string;
  port: number;
  close(): Promise<void>;
}

export async function freePort(): Promise<number> {
  return new Promise((resolve, reject) => {
    const s = net.createServer();
    s.once('error', reject);
    s.listen(0, '127.0.0.1', () => {
      const { port } = s.address() as net.AddressInfo;
      s.close(() => resolve(port));
    });
  });
}

export interface StaticOptions {
  /** Content-Security-Policy header to send with every file. */
  csp?: string;
  /** Fake tool endpoints: POST /api/v1/tools/<name> answers { tool, text, result, is_error }. Self-test only. */
  tools?: Record<string, (args: Record<string, unknown>) => unknown>;
}

export async function startStaticServer(root: string, opts: StaticOptions = {}): Promise<StaticServer> {
  const base = path.resolve(root);
  const server = http.createServer((req, res) => {
    const url = new URL(req.url || '/', 'http://127.0.0.1');
    const tool = /^\/api\/v1\/tools\/([\w.-]+)$/.exec(url.pathname);
    if (tool && req.method === 'POST') {
      const fn = opts.tools?.[tool[1]];
      if (!fn) {
        res.writeHead(404, { 'content-type': 'application/json' }).end(JSON.stringify({ error: 'tool not registered' }));
        return;
      }
      let body = '';
      req.on('data', (c) => (body += c));
      req.on('end', () => {
        const result = fn(body ? JSON.parse(body) : {});
        res.writeHead(200, { 'content-type': 'application/json' }).end(JSON.stringify({ tool: tool[1], text: JSON.stringify(result), result, is_error: false }));
      });
      return;
    }
    let rel = decodeURIComponent(url.pathname);
    if (rel.endsWith('/')) rel += 'index.html';
    const file = path.resolve(base, '.' + rel);
    if (file !== base && !file.startsWith(base + path.sep)) {
      res.writeHead(403).end('forbidden');
      return;
    }
    fs.readFile(file, (err, data) => {
      if (err) {
        res.writeHead(404, { 'content-type': 'text/plain' }).end('not found');
        return;
      }
      const headers: Record<string, string> = {
        'content-type': TYPES[path.extname(file)] || 'application/octet-stream',
        'cache-control': 'no-store',
      };
      if (opts.csp) headers['content-security-policy'] = opts.csp;
      res.writeHead(200, headers).end(data);
    });
  });
  const port = await freePort();
  await new Promise<void>((resolve, reject) => {
    server.once('error', reject);
    server.listen(port, '127.0.0.1', resolve);
  });
  return {
    baseURL: `http://127.0.0.1:${port}`,
    port,
    close: () => new Promise<void>((resolve) => server.close(() => resolve())),
  };
}
