#!/usr/bin/env node
// oracle.mjs prints the call edges the TypeScript type checker binds in a
// JavaScript or TypeScript repository, in the format of the Go oracle
// (../oracle/main.go):
//
//   caller_file <TAB> caller_name <TAB> callee_file <TAB> callee_name <TAB> kind
//
// Every call and `new` expression in every tracked source file is resolved
// with the compiler's own checker (getResolvedSignature, then the callee's
// symbol). An edge is printed when the declaration the checker bound is in
// the repository: not under node_modules, not a .d.ts.
//
// kind is
//   static     the call is bound to one function, method or accessor with a body
//   interface  it is bound to a member that has no body: an interface or type
//              literal's method, an abstract method. The callee is that member.
//   new        a constructor call; the callee is the class
//
// Caller: the innermost enclosing function that has a name: a function
// declaration, a method, accessor or constructor ("constructor"), or a
// function expression or arrow bound to a variable, a property or a class
// field, named by it. A call in an anonymous callback belongs to the nearest
// named function around it. A call outside every named function has the
// caller "<module>".
//
// Names are bare, as the Go oracle's are. A call through a function value (a
// parameter, a variable of function type) has no declaration the checker can
// name and is not printed.
//
//   node oracle.mjs --dir /path/to/repo [--ts /path/to/node_modules/typescript] [--no-tests]
//
// The typescript package is taken from --ts, else $TS_ORACLE_TYPESCRIPT, else
// resolved from this file and from the repository.
import { createRequire } from 'node:module';
import { execFileSync } from 'node:child_process';
import fs from 'node:fs';
import path from 'node:path';

const args = process.argv.slice(2);
function flag(name, fallback) {
  const i = args.indexOf(name);
  return i >= 0 ? args[i + 1] : fallback;
}
const root = fs.realpathSync(path.resolve(flag('--dir', '.')));
const withTests = !args.includes('--no-tests');

function loadTypeScript() {
  const tried = [];
  const from = flag('--ts', process.env.TS_ORACLE_TYPESCRIPT);
  for (const base of [from, import.meta.url, path.join(root, 'package.json')]) {
    if (!base) continue;
    try {
      if (base === from) return createRequire(import.meta.url)(path.resolve(from));
      return createRequire(base)('typescript');
    } catch (e) {
      tried.push(String(base));
    }
  }
  console.error('oracle-ts: no typescript package found (tried ' + tried.join(', ') + '); pass --ts');
  process.exit(1);
}
const ts = loadTypeScript();

const SOURCE = /\.(ts|tsx|mts|cts|js|jsx|mjs|cjs)$/;
const TEST = /(^|\/)(__tests__|tests?)\/|\.(test|spec)\.[cm]?[jt]sx?$/;

function listFiles() {
  let out;
  try {
    out = execFileSync('git', ['ls-files', '-z'], { cwd: root, maxBuffer: 1 << 28, stdio: ['ignore', 'pipe', 'ignore'] }).toString().split('\0');
  } catch {
    out = [];
    const walk = (dir) => {
      for (const e of fs.readdirSync(path.join(root, dir), { withFileTypes: true })) {
        if (e.name === 'node_modules' || e.name === '.git') continue;
        const rel = dir ? dir + '/' + e.name : e.name;
        if (e.isDirectory()) walk(rel);
        else out.push(rel);
      }
    };
    walk('');
  }
  return out.filter(Boolean);
}
const tracked = listFiles();
const sources = new Set(
  tracked.filter((f) => SOURCE.test(f) && !/\.d\.[cm]?ts$/.test(f) && !f.includes('node_modules/') && (withTests || !TEST.test(f))),
);

const realCache = new Map();
function rel(fileName) {
  let real = realCache.get(fileName);
  if (real === undefined) {
    try {
      real = fs.realpathSync(fileName);
    } catch {
      real = fileName;
    }
    realCache.set(fileName, real);
  }
  if (!real.startsWith(root + path.sep)) return '';
  return real.slice(root.length + 1).split(path.sep).join('/');
}
// inRepo is rel for a file an edge may end in: a source of the repository.
function inRepo(fileName) {
  const r = rel(fileName);
  if (!r || r.includes('node_modules/') || /\.d\.[cm]?ts$/.test(r) || !SOURCE.test(r)) return '';
  return r;
}

// Workspace packages, by name. An import of one that the compiler cannot
// resolve (the package is not built, or node_modules is absent) is resolved
// to the package's sources, so a call across packages is still bound.
const workspace = new Map();
for (const f of tracked) {
  if (path.basename(f) !== 'package.json' || f.includes('node_modules/')) continue;
  try {
    const pkg = JSON.parse(fs.readFileSync(path.join(root, f), 'utf8'));
    if (pkg.name) workspace.set(pkg.name, { dir: path.join(root, path.dirname(f)), pkg });
  } catch {
    // not JSON: not a package
  }
}
function firstString(v) {
  if (typeof v === 'string') return v;
  if (v && typeof v === 'object') {
    for (const k of ['types', 'import', 'default', 'require']) {
      const s = firstString(v[k]);
      if (s) return s;
    }
    for (const k of Object.keys(v)) {
      const s = firstString(v[k]);
      if (s) return s;
    }
  }
  return '';
}
function existingSource(base) {
  for (const ext of ['', '.ts', '.tsx', '.mts', '.cts', '.js', '.jsx', '.mjs', '/index.ts', '/index.tsx', '/index.js']) {
    const p = base + ext;
    if (fs.existsSync(p) && fs.statSync(p).isFile()) return p;
  }
  return '';
}
function resolveWorkspace(spec) {
  const parts = spec.split('/');
  const name = spec.startsWith('@') ? parts.slice(0, 2).join('/') : parts[0];
  const w = workspace.get(name);
  if (!w) return '';
  const sub = spec.slice(name.length + 1);
  const key = sub ? './' + sub : '.';
  const candidates = [];
  const exported = w.pkg.exports && typeof w.pkg.exports === 'object' ? firstString(w.pkg.exports[key]) : '';
  const entry = exported || (sub ? '' : firstString(w.pkg.exports) || w.pkg.types || w.pkg.module || w.pkg.main || '');
  if (entry) {
    const bare = entry.replace(/\.d\.[cm]?ts$|\.[cm]?jsx?$|\.tsx?$/, '');
    candidates.push(bare.replace(/^\.\/(dist|build|lib|out)\//, './src/'), bare);
  }
  candidates.push('./src/' + (sub || 'index'), './' + (sub || 'index'));
  for (const c of candidates) {
    const hit = existingSource(path.join(w.dir, c));
    if (hit) return hit;
  }
  return '';
}

function propName(name) {
  if (!name) return null;
  if (ts.isIdentifier(name) || ts.isStringLiteralLike(name) || ts.isNumericLiteral(name)) return name.text;
  if (ts.isPrivateIdentifier(name)) return name.text.replace(/^#/, '');
  if (ts.isComputedPropertyName(name) && ts.isStringLiteralLike(name.expression)) return name.expression.text;
  return null;
}

// functionName is the name a function-like node is known by, null when it
// has none.
function functionName(node) {
  switch (node.kind) {
    case ts.SyntaxKind.FunctionDeclaration:
      return node.name ? node.name.text : 'default';
    case ts.SyntaxKind.MethodDeclaration:
    case ts.SyntaxKind.MethodSignature:
    case ts.SyntaxKind.GetAccessor:
    case ts.SyntaxKind.SetAccessor:
    case ts.SyntaxKind.PropertySignature:
      return propName(node.name);
    case ts.SyntaxKind.Constructor:
      return 'constructor';
    case ts.SyntaxKind.FunctionExpression:
    case ts.SyntaxKind.ArrowFunction: {
      let p = node.parent;
      while (p && (ts.isParenthesizedExpression(p) || ts.isAsExpression(p) || ts.isSatisfiesExpression?.(p) || ts.isTypeAssertionExpression?.(p))) {
        p = p.parent;
      }
      if (p) {
        if (ts.isVariableDeclaration(p) && ts.isIdentifier(p.name)) return p.name.text;
        if (ts.isPropertyAssignment(p) || ts.isPropertyDeclaration(p)) return propName(p.name);
        if (ts.isBinaryExpression(p) && p.operatorToken.kind === ts.SyntaxKind.EqualsToken) {
          const left = p.left;
          if (ts.isIdentifier(left)) return left.text;
          if (ts.isPropertyAccessExpression(left)) return propName(left.name);
        }
        if (ts.isExportAssignment(p)) return 'default';
      }
      return node.name ? node.name.text : null;
    }
  }
  return null;
}

function isFunctionLike(node) {
  switch (node.kind) {
    case ts.SyntaxKind.FunctionDeclaration:
    case ts.SyntaxKind.MethodDeclaration:
    case ts.SyntaxKind.GetAccessor:
    case ts.SyntaxKind.SetAccessor:
    case ts.SyntaxKind.Constructor:
    case ts.SyntaxKind.FunctionExpression:
    case ts.SyntaxKind.ArrowFunction:
      return true;
  }
  return false;
}

const edges = new Set();
const stats = { calls: 0, bound: 0, outside: 0, unnamed: 0, unbound: 0 };

function calleeNameNode(expr) {
  while (ts.isParenthesizedExpression(expr) || ts.isNonNullExpression(expr) || ts.isAsExpression(expr)) expr = expr.expression;
  if (ts.isPropertyAccessExpression(expr)) return expr.name;
  if (ts.isElementAccessExpression(expr)) return expr.argumentExpression;
  return expr;
}

// declarationOf is the declaration the checker binds a call to, or null.
function declarationOf(checker, node) {
  let decl;
  try {
    decl = checker.getResolvedSignature(node)?.declaration;
  } catch {
    decl = undefined;
  }
  if (decl && decl.kind !== ts.SyntaxKind.JSDocSignature) return decl;
  let sym;
  try {
    sym = checker.getSymbolAtLocation(calleeNameNode(node.expression));
    if (sym && sym.flags & ts.SymbolFlags.Alias) sym = checker.getAliasedSymbol(sym);
  } catch {
    sym = undefined;
  }
  return sym?.valueDeclaration ?? sym?.declarations?.[0] ?? null;
}

// target turns a bound declaration into (file, name, kind), or null when the
// declaration is not a function, method or class with a name.
function target(checker, decl, isNew) {
  // An overload signature stands for its implementation.
  if ((ts.isFunctionDeclaration(decl) || ts.isMethodDeclaration(decl) || ts.isConstructorDeclaration(decl)) && !decl.body) {
    const sym = decl.symbol ?? (decl.name && checker.getSymbolAtLocation(decl.name));
    const impl = sym?.declarations?.find((d) => d.body);
    if (impl) decl = impl;
  }
  if (ts.isVariableDeclaration(decl) && decl.initializer) {
    let init = decl.initializer;
    while (ts.isParenthesizedExpression(init) || ts.isAsExpression(init)) init = init.expression;
    if (isFunctionLike(init)) decl = init;
  }
  if (ts.isPropertyAssignment(decl) || ts.isPropertyDeclaration(decl)) {
    let init = decl.initializer;
    while (init && (ts.isParenthesizedExpression(init) || ts.isAsExpression(init))) init = init.expression;
    if (init && isFunctionLike(init)) decl = init;
  }
  if (ts.isConstructorDeclaration(decl) || ts.isClassDeclaration(decl) || ts.isClassExpression(decl)) {
    const cls = ts.isConstructorDeclaration(decl) ? decl.parent : decl;
    let name = cls.name?.text;
    if (!name && cls.parent && ts.isVariableDeclaration(cls.parent) && ts.isIdentifier(cls.parent.name)) name = cls.parent.name.text;
    return name ? { decl: cls, name, kind: 'new' } : null;
  }
  if (isNew) return null;
  if (isFunctionLike(decl)) {
    const name = functionName(decl);
    if (!name) return null;
    return { decl, name, kind: decl.body ? 'static' : 'interface' };
  }
  if (ts.isMethodSignature(decl) || (ts.isPropertySignature(decl) && decl.type && ts.isFunctionTypeNode(decl.type))) {
    const name = propName(decl.name);
    return name ? { decl, name, kind: 'interface' } : null;
  }
  return null;
}

function scan(checker, sf, callerFile) {
  const visit = (node, caller) => {
    if (isFunctionLike(node)) {
      const name = functionName(node);
      if (name) caller = name;
    }
    const isNew = node.kind === ts.SyntaxKind.NewExpression;
    if (isNew || node.kind === ts.SyntaxKind.CallExpression) {
      stats.calls++;
      const decl = node.expression.kind === ts.SyntaxKind.ImportKeyword ? null : declarationOf(checker, node);
      if (!decl) {
        stats.unbound++;
      } else {
        const file = inRepo(decl.getSourceFile().fileName);
        const t = file ? target(checker, decl, isNew) : null;
        if (!file) stats.outside++;
        else if (!t) stats.unnamed++;
        else {
          stats.bound++;
          edges.add([callerFile, caller, inRepo(t.decl.getSourceFile().fileName) || file, t.name, t.kind].join('\t'));
        }
      }
    }
    ts.forEachChild(node, (c) => visit(c, caller));
  };
  visit(sf, '<module>');
}

const owned = new Set();
const parsed = new Map();
let programs = 0;
let diagnosticsFiles = 0;

function run(rootNames, options, label) {
  const todo = rootNames.filter((f) => {
    const r = rel(f);
    return r && sources.has(r) && !owned.has(r);
  });
  if (todo.length === 0) return;
  const host = ts.createCompilerHost(options, true);
  // One parse of each file for every project that reads it: the library and
  // dependency declarations are most of a program and the same in all.
  const parse = host.getSourceFile.bind(host);
  host.getSourceFile = (fileName, languageVersionOrOptions, onError, shouldCreate) => {
    const opts = typeof languageVersionOrOptions === 'object' ? languageVersionOrOptions : { languageVersion: languageVersionOrOptions };
    const key = [fileName, opts.languageVersion, opts.impliedNodeFormat ?? '', opts.setExternalModuleIndicator ? options.jsx ?? '' : '', options.moduleDetection ?? ''].join('|');
    let sf = parsed.get(key);
    if (!sf) {
      sf = parse(fileName, languageVersionOrOptions, onError, shouldCreate);
      if (sf) parsed.set(key, sf);
    }
    return sf;
  };
  const cache = ts.createModuleResolutionCache(host.getCurrentDirectory(), (x) => x, options);
  host.resolveModuleNameLiterals = (literals, containingFile, redirected, opts, containingSourceFile) =>
    literals.map((lit) => {
      const mode = ts.getModeForUsageLocation?.(containingSourceFile, lit, opts);
      const r = ts.resolveModuleName(lit.text, containingFile, opts, host, cache, redirected, mode);
      if (r.resolvedModule && fs.existsSync(r.resolvedModule.resolvedFileName)) {
        // A built declaration file of a workspace package hides its sources.
        const there = rel(r.resolvedModule.resolvedFileName);
        if (!there || !/\.d\.[cm]?ts$/.test(there) || there.includes('node_modules/')) return r;
      }
      const src = resolveWorkspace(lit.text);
      if (!src) return r;
      return { resolvedModule: { resolvedFileName: src, extension: path.extname(src), isExternalLibraryImport: false } };
    });
  let program;
  try {
    program = ts.createProgram({ rootNames, options, host });
  } catch (e) {
    console.error('oracle-ts: ' + label + ': ' + e.message);
    return;
  }
  programs++;
  const checker = program.getTypeChecker();
  for (const sf of program.getSourceFiles()) {
    const r = rel(sf.fileName);
    if (!r || !sources.has(r) || owned.has(r)) continue;
    // A file belongs to the nearest project that lists it; one only pulled
    // in by an import is left for its own project, or for the last pass.
    if (label !== 'fallback' && !todo.includes(sf.fileName) && !todo.some((f) => rel(f) === r)) continue;
    owned.add(r);
    if (program.getSyntacticDiagnostics(sf).length > 0) diagnosticsFiles++;
    scan(checker, sf, r);
  }
}

const base = { noEmit: true, skipLibCheck: true, allowJs: true, checkJs: false };
const configs = tracked
  .filter((f) => path.basename(f) === 'tsconfig.json' && !f.includes('node_modules/'))
  .sort((a, b) => b.split('/').length - a.split('/').length || (a < b ? -1 : 1));
for (const c of configs) {
  const parsed = ts.getParsedCommandLineOfConfigFile(path.join(root, c), {}, {
    ...ts.sys,
    onUnRecoverableConfigFileDiagnostic: () => {},
  });
  if (!parsed) continue;
  run(parsed.fileNames, { ...parsed.options, ...base, allowJs: parsed.options.allowJs ?? true }, c);
}
const rest = [...sources].filter((f) => !owned.has(f)).map((f) => path.join(root, f));
const unowned = rest.length;
run(rest, {
  ...base,
  target: ts.ScriptTarget.ESNext,
  module: ts.ModuleKind.ESNext,
  moduleResolution: ts.ModuleResolutionKind.Bundler,
  jsx: ts.JsxEmit.Preserve,
  allowImportingTsExtensions: true,
  esModuleInterop: true,
  resolveJsonModule: true,
}, 'fallback');

const out = [...edges].sort();
if (out.length) process.stdout.write(out.join('\n') + '\n');
console.error(
  `oracle-ts: typescript ${ts.version}, ${programs} programs (${configs.length} tsconfig.json), ${owned.size}/${sources.size} source files ` +
    `(${unowned} in no project, ${diagnosticsFiles} with syntax errors), ${out.length} distinct call edges; ` +
    `${stats.calls} call sites: ${stats.bound} bound in the repository, ${stats.outside} bound outside it, ` +
    `${stats.unnamed} bound to nothing with a name, ${stats.unbound} not bound`,
);
