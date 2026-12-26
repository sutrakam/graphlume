// Builds what the portal suite runs against, once per run:
//   1. the graphlume binary from this working tree (the portal's assets are embedded in it);
//   2. the synthetic payments-platform workspace with its git history
//      (tests/testdata/payments-platform/make-workspace.sh), plus a generated package with
//      260 routes and 60 tables so every inventory has more rows than one page (50);
//   3. its index, under a HOME that belongs to this run, so the developer's
//      ~/.graphlume (registry, hub.json) is never read or written;
//   4. the hub: `graphlume --json ui --foreground --port 0`, whose JSON line names the URL.
// PORTAL_URL and PORTAL_PROJECT are set for the workers. The returned function stops the hub.

import { ChildProcess, execFileSync, spawn } from 'child_process';
import * as fs from 'fs';
import * as path from 'path';

export const SUITE_ROOT = path.resolve(__dirname, '..');
export const REPO_ROOT = path.resolve(SUITE_ROOT, '..', '..');
export const BULK_ROUTES = 260;
export const BULK_TABLES = 60;

const id3 = (i: number) => String(i).padStart(3, '0');

export function bulkGo(routes: number, tables: number): string {
  const out = [
    '// Package bulk exists for the portal tests: enough routes and tables that',
    '// every inventory page has more rows than one page of an answer.',
    'package bulk',
    '',
    'import (',
    '\t"context"',
    '\t"database/sql"',
    '\t"net/http"',
    ')',
    '',
    '// Register adds the bulk routes.',
    'func Register(mux *http.ServeMux) {',
  ];
  for (let i = 1; i <= routes; i++) out.push(`\tmux.HandleFunc("GET /bulk/r${id3(i)}", Serve)`);
  out.push('}', '', '// Serve answers every bulk route.',
    'func Serve(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) }', '',
    '// Touch writes one row to every bulk table.', 'func Touch(ctx context.Context, db *sql.DB) error {');
  for (let i = 1; i <= tables; i++) {
    out.push(`\tif _, err := db.ExecContext(ctx, "INSERT INTO bulk_t${id3(i)} (id) VALUES (1)"); err != nil {`, '\t\treturn err', '\t}');
  }
  out.push('\treturn nil', '}', '');
  return out.join('\n');
}

export function bulkSQL(tables: number): string {
  const out: string[] = [];
  for (let i = 1; i <= tables; i++) out.push(`CREATE TABLE bulk_t${id3(i)} (\n    id bigint PRIMARY KEY\n);`);
  return out.join('\n') + '\n';
}

function readJSON(child: ChildProcess, timeoutMs: number): Promise<{ url: string; login_url?: string; project: string }> {
  return new Promise((resolve, reject) => {
    let buf = '';
    const timer = setTimeout(() => reject(new Error(`the hub printed no JSON within ${timeoutMs} ms: ${buf}`)), timeoutMs);
    child.once('exit', (code) => { clearTimeout(timer); reject(new Error(`the hub exited with ${code} before it was ready: ${buf}`)); });
    child.stdout!.on('data', (chunk: Buffer) => {
      buf += chunk.toString('utf8');
      try {
        const v = JSON.parse(buf);
        clearTimeout(timer);
        resolve(v);
      } catch { /* not a whole JSON value yet */ }
    });
  });
}

async function waitReady(url: string, timeoutMs: number): Promise<void> {
  const deadline = Date.now() + timeoutMs;
  let last = '';
  while (Date.now() < deadline) {
    try {
      const r = await fetch(url, { signal: AbortSignal.timeout(2000) });
      if (r.ok) { await r.arrayBuffer(); return; }
      last = `HTTP ${r.status}`;
    } catch (e) { last = (e as Error).message; }
    await new Promise((r) => setTimeout(r, 150));
  }
  throw new Error(`the portal at ${url} was not ready within ${timeoutMs} ms (${last})`);
}

/* Go's caches stay where they are: moving only HOME would make Go fetch its
   toolchain and modules again under the run's HOME. Read with the real HOME. */
function goCaches(): NodeJS.ProcessEnv {
  try {
    const [mod, cache, gopath] = execFileSync('go', ['env', 'GOMODCACHE', 'GOCACHE', 'GOPATH'], { encoding: 'utf8' }).trim().split('\n');
    return { GOMODCACHE: mod, GOCACHE: cache, GOPATH: gopath };
  } catch {
    return {};
  }
}

export default async function globalSetup(): Promise<() => Promise<void>> {
  const runDir = path.resolve(process.env.PORTAL_OUT_DIR || path.join(SUITE_ROOT, '.out', `${Date.now().toString(36)}-${process.pid}`));
  fs.mkdirSync(runDir, { recursive: true });
  fs.mkdirSync(path.join(SUITE_ROOT, '.out'), { recursive: true });
  fs.writeFileSync(path.join(SUITE_ROOT, '.out', 'LATEST'), runDir + '\n');
  const home = path.join(runDir, 'home');
  const project = path.join(runDir, 'payments-platform');
  fs.mkdirSync(home, { recursive: true });
  const logFile = path.join(runDir, 'setup.log');
  const log = fs.openSync(logFile, 'a');
  const env: NodeJS.ProcessEnv = {
    ...process.env,
    ...goCaches(),
    HOME: home,
    XDG_CONFIG_HOME: path.join(home, '.config'),
    XDG_CACHE_HOME: path.join(home, '.cache'),
    XDG_DATA_HOME: path.join(home, '.local', 'share'),
    GIT_AUTHOR_DATE: '2026-01-02T00:00:00Z',
    GIT_COMMITTER_DATE: '2026-01-02T00:00:00Z',
  };
  const run = (cmd: string, args: string[], cwd: string) =>
    execFileSync(cmd, args, { cwd, env: { ...env, HOME: cmd === 'go' ? process.env.HOME : home }, stdio: ['ignore', log, log], timeout: 300_000 });

  const bin = process.env.GRAPHLUME_BIN ? path.resolve(process.env.GRAPHLUME_BIN) : path.join(SUITE_ROOT, '.out', 'bin', 'graphlume');
  // GOARCH: a Go toolchain run under Rosetta defaults to amd64; build for the machine.
  if (!process.env.GRAPHLUME_BIN) {
    execFileSync('go', ['build', '-o', bin, './cmd/graphlume'], {
      cwd: REPO_ROOT, env: { ...process.env, ...(process.platform === 'darwin' && process.arch === 'arm64' ? { GOARCH: 'arm64' } : {}) },
      stdio: ['ignore', log, log], timeout: 300_000,
    });
  }

  run('bash', [path.join(REPO_ROOT, 'tests', 'testdata', 'payments-platform', 'make-workspace.sh'), project], REPO_ROOT);
  fs.mkdirSync(path.join(project, 'services', 'bulk'), { recursive: true });
  fs.writeFileSync(path.join(project, 'services', 'bulk', 'go.mod'), 'module example.com/payments-platform/services/bulk\n\ngo 1.22\n');
  fs.writeFileSync(path.join(project, 'services', 'bulk', 'bulk.go'), bulkGo(BULK_ROUTES, BULK_TABLES));
  fs.writeFileSync(path.join(project, 'db', 'migrations', '900_bulk.sql'), bulkSQL(BULK_TABLES));
  // Audit plan 5: two more repositories, each indexed on its own, and an
  // estate in payments-platform that reads them together. checkout-api calls
  // into payments-core's Go module, so the Estate page has links to show.
  // Both are registered in this run's HOME, which gives the hub more than one
  // project (plan 6 switches between them).
  const workspace = path.join(REPO_ROOT, 'tests', 'testdata', 'payments-platform', 'workspace');
  const members: Record<string, string> = {
    'checkout-api': path.join(runDir, 'checkout-api'),
    'payments-core': path.join(runDir, 'payments-core'),
  };
  const memberSources: Record<string, string> = {
    'checkout-api': path.join(workspace, 'services', 'checkout-api'),
    'payments-core': path.join(workspace, 'libs', 'payments-core'),
  };
  for (const [name, dir] of Object.entries(members)) {
    fs.cpSync(memberSources[name], dir, { recursive: true });
    run('git', ['init', '-q', '-b', 'main'], dir);
    run('git', ['add', '-A'], dir);
    run('git', ['-c', 'user.name=AR', '-c', 'user.email=ar@example.invalid', '-c', 'commit.gpgsign=false',
      'commit', '-q', '-m', `${name}: its own repository`], dir);
    run(bin, ['init', '--index', '--project', dir], dir);
  }
  fs.writeFileSync(path.join(project, 'estate.yml'), ['members:',
    ...Object.entries(members).map(([name, dir]) => `  - name: ${name}\n    index: ${path.join(dir, '.graphlume', 'index.db')}`),
    ''].join('\n'));
  // The members sit outside this repository, and a repository's own
  // .graphlume.yml may only name an estate inside it, so the estate is named in
  // this run's user config: the way a person who trusts it does (docs/security.md).
  const estateFile = path.join(project, 'estate.yml');
  for (const dir of [path.join(home, 'Library', 'Application Support', 'graphlume'), path.join(home, '.config', 'graphlume')]) {
    fs.mkdirSync(dir, { recursive: true });
    fs.appendFileSync(path.join(dir, 'config.yml'), `\nestate: ${estateFile}\n`);
  }
  process.env.PORTAL_MEMBERS = JSON.stringify(members);
  run('git', ['add', '-A'], project);
  run('git', ['-c', 'user.name=AR', '-c', 'user.email=ar@example.invalid', 'commit', '-q', '-m', 'bulk: routes and tables for the portal tests'], project);
  run(bin, ['init', '--index', '--project', project], project);
  fs.closeSync(log);

  const hubLog = fs.openSync(path.join(runDir, 'hub.log'), 'a');
  const hub = spawn(bin, ['--json', 'ui', '--foreground', '--port', '0', '--project', project], {
    cwd: project, env, stdio: ['ignore', 'pipe', hubLog],
  });
  let info: { url: string; login_url?: string; project: string };
  try {
    info = await readJSON(hub, 60_000);
    await waitReady(info.url, 30_000);
  } catch (e) {
    hub.kill('SIGTERM');
    throw new Error(`${(e as Error).message}\nsee ${logFile} and ${path.join(runDir, 'hub.log')}`);
  }
  process.env.PORTAL_URL = info.url.endsWith('/') ? info.url : info.url + '/';
  process.env.PORTAL_PROJECT = project;
  // The hub never returns its token; it reaches a page only through the URL
  // `graphlume ui` prints (?hub_token=…), as it does for a user.
  const token = info.login_url ? new URL(info.login_url).searchParams.get('hub_token') : null;
  if (!token) { hub.kill('SIGTERM'); throw new Error(`the hub printed no login_url with a hub_token: ${JSON.stringify(info)}`); }
  process.env.PORTAL_HUB_TOKEN = token;
  // The link's token is traded for an HttpOnly session cookie on its first
  // visit; the pages of every spec start with that cookie.
  const login = await fetch(info.login_url!, { redirect: 'manual' });
  const cookie = /graphlume_hub=([0-9a-f]+)/.exec(login.headers.get('set-cookie') ?? '');
  if (!cookie) { hub.kill('SIGTERM'); throw new Error(`the hub set no session cookie for its login_url (${login.status})`); }
  process.env.PORTAL_HUB_COOKIE = cookie[1];
  // The login page also keeps the page key every API request carries.
  const key = /setItem\("graphlume\.page_key", "([0-9a-f]+)"\)/.exec(await login.text());
  if (!key) { hub.kill('SIGTERM'); throw new Error('the login page holds no page key'); }
  process.env.PORTAL_PAGE_KEY = key[1];
  process.env.PORTAL_BIN = bin;
  process.env.PORTAL_HOME = home; // specs that index a project of their own register it here

  return async () => {
    if (hub.exitCode === null) {
      const gone = new Promise((r) => hub.once('exit', r));
      hub.kill('SIGTERM');
      await gone;
    }
    fs.closeSync(hubLog);
  };
}
