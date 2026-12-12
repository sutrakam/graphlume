#!/usr/bin/env python3
"""Compare GraphLume's Go callers with gopls's call hierarchy (audit check 5).

Usage: gopls-callers-compare.py <repo> [count] [path-prefix]

<repo> must already be indexed and resolved by GraphLume (.graphlume/index.db)
and must build offline (its modules in the module cache). The script picks
`count` (default 20) exported functions with callers in other packages, one per
package directory, in path order, under path-prefix (default internal/), and for each runs
`gopls call_hierarchy file:line:col`. A call site is (file, line). For every
function it reports the sites gopls lists, the sites GraphLume lists (CALLS
edges, any tier and at high or above), and the same restricted to callers in
another package. A text search baseline counts the lines matching
`\\bName\\s*\\(` in .go files, which is what grep returns for the name.

Nothing is downloaded: GOPROXY=off and GOFLAGS=-mod=mod are set for gopls.
"""
import os
import re
import sqlite3
import subprocess
import sys


def gopls_sites(repo, path, line, col):
    env = dict(os.environ, GOPROXY="off", GOFLAGS="-mod=mod")
    out = subprocess.run(
        ["gopls", "call_hierarchy", f"{path}:{line}:{col}"],
        cwd=repo, env=env, capture_output=True, text=True, timeout=600,
    ).stdout
    sites = set()
    for l in out.splitlines():
        m = re.match(r"caller\[\d+\]: ranges (.+?) in (\S+) from/to", l)
        if not m:
            continue
        f = os.path.relpath(m.group(2), repo)
        for r in m.group(1).split(", "):
            sites.add((f, int(r.split(":")[0])))
    return sites


def main():
    repo = os.path.abspath(sys.argv[1])
    count = int(sys.argv[2]) if len(sys.argv) > 2 else 20
    prefix = sys.argv[3] if len(sys.argv) > 3 else "internal/"
    db = sqlite3.connect(os.path.join(repo, ".graphlume", "index.db"))
    rows = db.execute("""
        SELECT s.id, s.name, f.path, s.start_line
          FROM symbols s JOIN files f ON f.id = s.file_id
         WHERE s.kind = 'function' AND s.exported = 1 AND f.language = 'go' AND f.path LIKE ? || '%'
           AND f.path NOT LIKE '%\\_test.go' ESCAPE '\\'
           AND EXISTS (SELECT 1 FROM edges_v e JOIN symbols c ON c.id = e.src_id
                        JOIN files cf ON cf.id = c.file_id
                        WHERE e.dst_id = s.id AND e.kind = 'CALLS'
                          AND rtrim(cf.path, replace(cf.path, '/', '')) <> rtrim(f.path, replace(f.path, '/', '')))
         ORDER BY f.path, s.start_line""", (prefix,)).fetchall()
    picked, dirs = [], set()
    for r in rows:
        d = os.path.dirname(r[2])
        if d not in dirs:
            dirs.add(d)
            picked.append(r)
        if len(picked) == count:
            break

    tot = dict(gopls=0, gl=0, gl_right=0, glh=0, glh_right=0, x_gopls=0, x_gl_right=0, x_glh_right=0, grep=0, grep_right=0)
    print("function\tgopls\tgl_found/gl\tgl_high_found/gl_high\tcross_pkg gopls\tcross gl_found\tcross gl_high_found\tgrep_found/grep")
    for sid, name, path, line in picked:
        lines = open(os.path.join(repo, path), encoding="utf-8", errors="replace").read().splitlines()
        # A symbol's range can start at its doc comment: the position gopls
        # needs is the name in the func line.
        decl = re.compile(r"\bfunc\s+(?:\([^)]*\)\s*)?(" + re.escape(name) + r")\b")
        col = 0
        for i in range(line - 1, min(line + 40, len(lines))):
            m = decl.search(lines[i])
            if m:
                line, col = i + 1, m.start(1) + 1
                break
        if col == 0:
            print(f"{path}:{name}\tdeclaration not found, skipped", flush=True)
            continue
        truth = gopls_sites(repo, path, line, col)
        edges = db.execute("""
            SELECT e.evidence_file, e.evidence_line, e.confidence FROM edges_v e
             WHERE e.dst_id = ? AND e.kind = 'CALLS'""", (sid,)).fetchall()
        gl = {(f, l) for f, l, _ in edges}
        glh = {(f, l) for f, l, c in edges if c in ("high", "exact")}
        d = os.path.dirname(path)
        cross = {s for s in truth if os.path.dirname(s[0]) != d}
        pat = re.compile(r"(?<![\w$])" + re.escape(name) + r"\s*\(")
        grep = set()
        for root, dnames, fnames in os.walk(repo):
            dnames[:] = [x for x in dnames if x not in (".git", ".graphlume", "vendor", "testdata")]
            for fn in fnames:
                if fn.endswith(".go"):
                    p = os.path.join(root, fn)
                    rel = os.path.relpath(p, repo)
                    for i, t in enumerate(open(p, encoding="utf-8", errors="replace"), 1):
                        if pat.search(t) and not (rel == path and i == line):
                            grep.add((rel, i))
        tot["gopls"] += len(truth)
        tot["gl"] += len(gl)
        tot["gl_right"] += len(gl & truth)
        tot["glh"] += len(glh)
        tot["glh_right"] += len(glh & truth)
        tot["x_gopls"] += len(cross)
        tot["x_gl_right"] += len(gl & cross)
        tot["x_glh_right"] += len(glh & cross)
        tot["grep"] += len(grep)
        tot["grep_right"] += len(grep & truth)
        print(f"{path}:{name}\t{len(truth)}\t{len(gl & truth)}/{len(gl)}\t{len(glh & truth)}/{len(glh)}"
              f"\t{len(cross)}\t{len(gl & cross)}\t{len(glh & cross)}\t{len(grep & truth)}/{len(grep)}", flush=True)

    def ratio(a, b):
        return f"{a / b:.3f}" if b else "n/a"
    print(f"\nfunctions={len(picked)} gopls_sites={tot['gopls']} cross_package={tot['x_gopls']}")
    print(f"graphlume any tier: recall {ratio(tot['gl_right'], tot['gopls'])} precision {ratio(tot['gl_right'], tot['gl'])}"
          f" cross-package recall {ratio(tot['x_gl_right'], tot['x_gopls'])}")
    print(f"graphlume high+:    recall {ratio(tot['glh_right'], tot['gopls'])} precision {ratio(tot['glh_right'], tot['glh'])}"
          f" cross-package recall {ratio(tot['x_glh_right'], tot['x_gopls'])}")
    print(f"grep Name(:         recall {ratio(tot['grep_right'], tot['gopls'])} precision {ratio(tot['grep_right'], tot['grep'])}")


if __name__ == "__main__":
    main()
