#!/usr/bin/env python3
"""oracle.py prints the call edges pyright binds in a Python repository, in
the format of the Go oracle (../oracle/main.go):

    caller_file <TAB> caller_name <TAB> callee_file <TAB> callee_name <TAB> kind

pyright has no command that exports call resolution, so this drives its
language server: every call expression in every tracked .py file is found with
Python's own `ast`, and pyright is asked where the callee's name is defined
(textDocument/definition, the same binding its type checker uses). An edge is
printed when that definition is a `def` or a `class` in a tracked .py file of
the repository.

kind is
    static   pyright names one function or method
    new      the callee is a class (a constructor call); the callee is the class
    dynamic  pyright names more than one function for the call (a union of
             receiver types, a name defined on two branches); one row each

Caller: the innermost enclosing `def`, by its bare name. A lambda or a
comprehension belongs to the function around it, a class body to whatever
encloses the class, and a decorator or a parameter default to the scope the
function is defined in. Code outside every function has the caller
"<module>".

    python3 oracle.py --dir /path/to/repo --langserver /path/to/node_modules/pyright/langserver.index.js
                      [--python /path/to/venv/bin/python] [--node node] [--no-tests]

Run it with a Python at least as new as the repository's syntax: a file this
interpreter cannot parse is skipped and counted. --python is the interpreter
whose site-packages pyright reads the repository's dependencies from; without
them a call on a value an installed package returns is not bound.
"""
import argparse
import ast
import json
import os
import queue
import re
import subprocess
import sys
import threading
from urllib.parse import quote, unquote, urlparse

ap = argparse.ArgumentParser()
ap.add_argument("--dir", default=".")
ap.add_argument("--langserver", default=os.environ.get("PY_ORACLE_LANGSERVER"))
ap.add_argument("--python", default=os.environ.get("PY_ORACLE_PYTHON"))
ap.add_argument("--node", default="node")
ap.add_argument("--no-tests", action="store_true")
ap.add_argument("--unbound", help="write the call sites pyright gave no definition for to this file")
a = ap.parse_args()
if not a.langserver:
    sys.exit("oracle-py: pass --langserver (pyright's langserver.index.js)")
ROOT = os.path.realpath(a.dir)
TEST = re.compile(r"(^|/)(tests?|testing)/|(^|/)test_[^/]*\.py$|_test\.py$|(^|/)conftest\.py$")


def tracked():
    try:
        out = subprocess.run(["git", "ls-files", "-z", "--", "*.py"], cwd=ROOT, capture_output=True, check=True).stdout
        files = [f for f in out.decode().split("\0") if f]
    except (subprocess.CalledProcessError, OSError):
        files = []
    if not files:  # not a git checkout, or nothing tracked here
        for d, dirs, fs in os.walk(ROOT):
            dirs[:] = [x for x in dirs if x not in (".git", "node_modules", ".venv", "venv", "__pycache__")]
            files += [os.path.relpath(os.path.join(d, f), ROOT) for f in fs if f.endswith(".py")]
    files = [f.replace(os.sep, "/") for f in files if os.path.isfile(os.path.join(ROOT, f))]
    return sorted(f for f in files if not (a.no_tests and TEST.search(f)))


FILES = tracked()
FILESET = set(FILES)


def utf16_col(line, byte_col):
    return len(line.encode()[:byte_col].decode(errors="replace").encode("utf-16-le")) // 2


class Source:
    """One file: its text, its call sites and the definitions by position."""

    def __init__(self, rel):
        self.rel = rel
        with open(os.path.join(ROOT, rel), encoding="utf-8", errors="replace") as f:
            self.text = f.read()
        self.lines = self.text.split("\n")
        self.tree = None
        try:
            self.tree = ast.parse(self.text)
        except (SyntaxError, ValueError, RecursionError):
            pass
        self._defs = None

    def calls(self):
        """(line0, utf16 column, caller, callee token) for each call whose
        callee is a name or an attribute."""
        out = []

        def visit(node, caller):
            if isinstance(node, (ast.FunctionDef, ast.AsyncFunctionDef)):
                # Decorators, defaults and annotations run where the function
                # is defined; only the body runs as the function.
                for part in node.decorator_list + node.args.defaults + [d for d in node.args.kw_defaults if d]:
                    visit(part, caller)
                for arg in node.args.posonlyargs + node.args.args + node.args.kwonlyargs + [node.args.vararg, node.args.kwarg]:
                    if arg is not None and arg.annotation is not None:
                        visit(arg.annotation, caller)
                if node.returns is not None:
                    visit(node.returns, caller)
                for stmt in node.body:
                    visit(stmt, node.name)
                return
            if isinstance(node, ast.Call):
                f = node.func
                if isinstance(f, ast.Name):
                    out.append((f.lineno - 1, utf16_col(self.lines[f.lineno - 1], f.col_offset), caller, f.id))
                elif isinstance(f, ast.Attribute) and f.end_lineno is not None:
                    line = self.lines[f.end_lineno - 1]
                    col = f.end_col_offset - len(f.attr.encode())
                    if line.encode()[col:f.end_col_offset].decode(errors="replace") == f.attr:
                        out.append((f.end_lineno - 1, utf16_col(line, col), caller, f.attr))
            for child in ast.iter_child_nodes(node):
                visit(child, caller)

        if self.tree is not None:
            visit(self.tree, "<module>")
        return out

    def definition_at(self, line0, col16):
        """The def or class whose NAME starts at this position: (kind, name,
        enclosing class or ""), or None."""
        if self._defs is None:
            self._defs = {}
            if self.tree is not None:

                def visit(node, cls):
                    for child in ast.iter_child_nodes(node):
                        if isinstance(child, (ast.FunctionDef, ast.AsyncFunctionDef, ast.ClassDef)):
                            kind = "class" if isinstance(child, ast.ClassDef) else "def"
                            # The name follows the keyword, on the def's own line.
                            line = self.lines[child.lineno - 1]
                            m = re.compile(r"(?:async\s+)?(?:def|class)\s+(" + re.escape(child.name) + r")\b").search(
                                line, len(line.encode()[:child.col_offset].decode(errors="replace")))
                            if m:
                                col = len(line[:m.start(1)].encode("utf-16-le")) // 2
                                self._defs[(child.lineno - 1, col)] = (kind, child.name, cls)
                            visit(child, child.name if kind == "class" else "")
                        else:
                            visit(child, cls)

                visit(self.tree, "")
        return self._defs.get((line0, col16))


class Pyright:
    def __init__(self):
        env = dict(os.environ)
        self.p = subprocess.Popen([a.node, a.langserver, "--stdio"], stdin=subprocess.PIPE, stdout=subprocess.PIPE,
                                  stderr=subprocess.DEVNULL, env=env)
        self.q = queue.Queue()
        self.next_id = 0
        threading.Thread(target=self._read, daemon=True).start()

    def _read(self):
        f = self.p.stdout
        while True:
            length = 0
            while True:
                line = f.readline()
                if not line:
                    self.q.put(None)
                    return
                line = line.strip()
                if not line:
                    break
                if line.lower().startswith(b"content-length:"):
                    length = int(line.split(b":")[1])
            self.q.put(json.loads(f.read(length)))

    def send(self, msg):
        body = json.dumps(msg).encode()
        self.p.stdin.write(b"Content-Length: %d\r\n\r\n" % len(body) + body)

    def notify(self, method, params):
        self.send({"jsonrpc": "2.0", "method": method, "params": params})

    def request(self, method, params):
        self.next_id += 1
        self.send({"jsonrpc": "2.0", "id": self.next_id, "method": method, "params": params})
        return self.next_id

    def collect(self, ids):
        """Reads until every id has its response, answering what the server asks."""
        self.p.stdin.flush()
        want, got = set(ids), {}
        while want:
            msg = self.q.get()
            if msg is None:
                sys.exit("oracle-py: pyright exited")
            if "method" in msg and "id" in msg:  # a request from the server
                result = None
                if msg["method"] == "workspace/configuration":
                    result = [self.setting(i.get("section")) for i in msg["params"]["items"]]
                self.send({"jsonrpc": "2.0", "id": msg["id"], "result": result})
                self.p.stdin.flush()
            elif "id" in msg and msg["id"] in want:
                want.discard(msg["id"])
                got[msg["id"]] = msg.get("result")
        return got

    @staticmethod
    def setting(section):
        if section == "python":
            return {"pythonPath": a.python} if a.python else {}
        if section == "python.analysis":
            return {"diagnosticMode": "openFilesOnly", "typeCheckingMode": "off", "autoSearchPaths": True,
                    "useLibraryCodeForTypes": True}
        return None


def uri(rel):
    return "file://" + quote(os.path.join(ROOT, rel))


def from_uri(u):
    p = os.path.realpath(unquote(urlparse(u).path))
    if not p.startswith(ROOT + os.sep):
        return ""
    return p[len(ROOT) + 1:].replace(os.sep, "/")


def main():
    srcs = {}

    def source(rel):
        if rel not in srcs:
            srcs[rel] = Source(rel)
        return srcs[rel]

    ls = Pyright()
    init = ls.request("initialize", {
        "processId": os.getpid(), "rootUri": "file://" + quote(ROOT),
        "workspaceFolders": [{"uri": "file://" + quote(ROOT), "name": "repo"}],
        "capabilities": {"workspace": {"configuration": True, "workspaceFolders": True},
                         "textDocument": {"definition": {"linkSupport": False}}},
    })
    info = ls.collect([init])[init] or {}
    ls.notify("initialized", {})
    version = (info.get("serverInfo") or {}).get("version", "")
    if not version:
        try:
            with open(os.path.join(os.path.dirname(os.path.abspath(a.langserver)), "package.json")) as f:
                version = json.load(f).get("version", "?")
        except (OSError, ValueError):
            version = "?"

    edges = set()
    unbound = open(a.unbound, "w") if a.unbound else None
    st = {"files": 0, "unparsed": 0, "calls": 0, "bound": 0, "outside": 0, "unnamed": 0, "unbound": 0}
    for n, rel in enumerate(FILES):
        src = source(rel)
        if src.tree is None:
            st["unparsed"] += 1
            continue
        st["files"] += 1
        sites = src.calls()
        if not sites:
            continue
        ls.notify("textDocument/didOpen", {"textDocument": {"uri": uri(rel), "languageId": "python", "version": 1,
                                                             "text": src.text}})
        ids = [ls.request("textDocument/definition", {"textDocument": {"uri": uri(rel)},
                                                      "position": {"line": line, "character": col}})
               for line, col, _, _ in sites]
        answers = ls.collect(ids)
        ls.notify("textDocument/didClose", {"textDocument": {"uri": uri(rel)}})
        for rid, (line, col, caller, token) in zip(ids, sites):
            st["calls"] += 1
            res = answers.get(rid)
            locs = res if isinstance(res, list) else ([res] if res else [])
            if not locs:
                st["unbound"] += 1
                if unbound is not None:
                    unbound.write("%s\t%d\t%d\t%s\n" % (rel, line + 1, col, token))
                continue
            targets, outside = set(), False
            for loc in locs:
                target = from_uri(loc.get("uri") or loc.get("targetUri") or "")
                rng = loc.get("range") or loc.get("targetSelectionRange") or {}
                if not target or target not in FILESET:
                    outside = True
                    continue
                d = source(target).definition_at(rng["start"]["line"], rng["start"]["character"])
                if d is None:
                    continue  # a variable, a parameter, an import: nothing a call can be said to reach
                kind, name, cls = d
                if kind == "class":
                    targets.add((target, name, "new"))
                elif name in ("__init__", "__new__") and token != name and cls:
                    targets.add((target, cls, "new"))  # Foo(...) answered with Foo.__init__
                else:
                    targets.add((target, name, "static"))
            if not targets:
                st["outside" if outside else "unnamed"] += 1
                continue
            st["bound"] += 1
            # A class and its __init__ are one constructor call.
            statics = {t for t in targets if t[2] == "static"}
            for target, name, kind in sorted(targets):
                if kind == "static" and len(statics) > 1:
                    kind = "dynamic"
                edges.add((rel, caller, target, name, kind))
        if n % 200 == 199:
            print("oracle-py: %d/%d files" % (n + 1, len(FILES)), file=sys.stderr, flush=True)

    for e in sorted(edges):
        print("\t".join(e))
    print("oracle-py: pyright %s, python %s for syntax, %d files read (%d this interpreter cannot parse), "
          "%d distinct call edges; %d call sites: %d bound in the repository, %d bound outside it, "
          "%d bound to nothing a call reaches by name, %d not bound" % (
              version, sys.version.split()[0], st["files"], st["unparsed"], len(edges), st["calls"], st["bound"],
              st["outside"], st["unnamed"], st["unbound"]), file=sys.stderr)
    try:
        ls.p.kill()
    except OSError:
        pass


if __name__ == "__main__":
    main()
