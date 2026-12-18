#!/usr/bin/env python3
"""Language sweep: GraphLume's tree-sitter index and its compiler path on one
public repository per language, with codebase-memory-mcp on the same copies.

    langsweep.py clone  [--group g1] [--repos a,b]     shallow clone at the pinned commit
    langsweep.py run    [--group g1] [--repos a,b] [--steps ts,cc,agree,sample,cbm]
                        (cbmedges: redo E's edge export and comparison without re-indexing)
    langsweep.py table  [--group g1]                   print the result tables as Markdown

Steps, each writing into $LANGSWEEP_ROOT/results-<group>/<repo>.json:

    ts      A  fresh copy, `graphlume index --full -q`: wall, peak RSS, files,
               symbols, references and edges of the heuristic index
    cc      B  second fresh copy, the same index and then
               `graphlume resolve --foreground --json` with no build consent
    agree   C  heuristic call edges (copy A) against the call edges the
               compiler proved (copy B); the definitions are in agreement()
    sample  D  25 call edges and 10 definitions drawn with a fixed seed, with
               the source lines, written to <repo>.sample.txt for a person to judge
    cbm     E  codebase-memory-mcp cold index on a third copy, its call edges,
               and the edge-level comparison against the compiler's edges

Everything lives under $LANGSWEEP_ROOT (default
/tmp/graphlume-competitive-bench/langsweep): repos/, work/<group>/, bin/graphlume,
home/<group> (HOME of every graphlume run), home-cbm/<group>, cache/ (Go and npm
caches). Nothing is installed and nothing of a repository is built: Go modules
are offline (GOPROXY=off), npm is offline, and resolve runs without
--allow-repo-build. A run past its cap is killed and recorded as TIMEOUT; a
failure is recorded as ERROR; nothing is retried.
"""
import argparse
import glob
import json
import os
import random
import re
import shutil
import signal
import sqlite3
import subprocess
import sys
import tempfile
import time

ROOT = os.path.realpath(os.environ.get("LANGSWEEP_ROOT", "/tmp/graphlume-competitive-bench/langsweep"))
GL = os.environ.get("LANGSWEEP_GRAPHLUME", ROOT + "/bin/graphlume")
CBM_DIR = os.environ.get("LANGSWEEP_CBM_DIR", os.path.dirname(ROOT) + "/tools/cbm")
HERE = os.path.dirname(os.path.abspath(__file__))
REPOS_FILE = os.environ.get("LANGSWEEP_REPOS", HERE + "/langsweep-repos.tsv")
INDEX_CAP = int(os.environ.get("LANGSWEEP_INDEX_CAP", "600"))
RESOLVE_CAP = int(os.environ.get("LANGSWEEP_RESOLVE_CAP", "900"))
SEED = int(os.environ.get("LANGSWEEP_SEED", "20261218"))
MODULE = "<module>"

# A line that opens a definition, per GraphLume language id; group "n" is the name.
DEFS = {
    "go": r"^(?:func\s+(?:\([^)]*\)\s*)?|type\s+)(?P<n>\w+)",
    "typescript": r"^\s*(?:export\s+)?(?:default\s+)?(?:declare\s+)?(?:abstract\s+)?(?:async\s+)?(?:function\*?|class|interface|enum)\s+(?P<n>[\w$]+)",
    "javascript": r"^\s*(?:export\s+)?(?:default\s+)?(?:async\s+)?(?:function\*?|class)\s+(?P<n>[\w$]+)|^\s*(?:[\w$.]+\.)(?P<n2>[\w$]+)\s*=\s*(?:async\s+)?function\b",
    "python": r"^\s*(?:async\s+)?(?:def|class)\s+(?P<n>\w+)",
    "java": r"^\s*(?:(?:public|private|protected|static|final|abstract|sealed|strictfp)\s+)*(?:class|interface|enum|record)\s+(?P<n>\w+)|^\s+(?:(?:public|private|protected|static|final|abstract|synchronized|native|default)\s+)+(?:<[^>]+>\s+)?[\w.<>\[\]?, ]+\s+(?P<n2>\w+)\s*\([^;]*$",
    "kotlin": r"^\s*(?:(?:public|private|protected|internal|open|abstract|override|inline|actual|expect|suspend|operator|infix|data|sealed|final|tailrec|external|enum|annotation|value|fun)\s+)*(?:fun\s+(?:<[^>]+>\s+)?(?:[\w.<>?, ]+\.)?|class\s+|interface\s+|object\s+)(?P<n>\w+)",
    "rust": r"^\s*(?:pub(?:\([^)]*\))?\s+)?(?:(?:const|async|unsafe|extern\s+\"C\")\s+)*(?:fn|struct|enum|trait|union|mod)\s+(?P<n>\w+)",
    "c": r"^(?:static\s+|inline\s+|extern\s+)*[\w\s\*]+?\b(?P<n>\w+)\s*\([^;]*\)\s*\{?\s*$|^(?:typedef\s+)?(?:struct|enum|union)\s+(?P<n2>\w+)\s*\{",
    "cpp": r"^\s*(?:template\s*<[^>]*>\s*)?(?:class|struct|enum(?:\s+class)?)\s+(?P<n>\w+)[^;]*$|^(?:[\w:<>,\s\*&~]+?)\b(?P<n2>\w+)\s*\([^;]*\)\s*(?:const\s*)?(?:noexcept\s*)?\{\s*$",
    "c_sharp": r"^\s*(?:(?:public|private|protected|internal|static|sealed|abstract|partial|readonly|ref)\s+)*(?:class|interface|struct|enum|record)\s+(?P<n>\w+)|^\s+(?:(?:public|private|protected|internal|static|virtual|override|abstract|async|sealed|new)\s+)+[\w.<>\[\]?, ]+\s+(?P<n2>\w+)\s*\([^;]*$",
    "ruby": r"^\s*(?:def\s+(?:self\.)?(?P<n>[\w?!=]+)|(?:class|module)\s+(?:\w+::)*(?P<n2>\w+))",
    "php": r"^\s*(?:(?:public|private|protected|static|final|abstract)\s+)*function\s+&?(?P<n>\w+)|^\s*(?:final\s+|abstract\s+)?(?:class|interface|trait|enum)\s+(?P<n2>\w+)",
    "swift": r"^\s*(?:(?:public|private|fileprivate|internal|open|final|static|class|override|mutating|@\w+)\s+)*(?:func\s+(?P<n>\w+)|(?:class|struct|enum|protocol|actor)\s+(?P<n2>\w+))",
    "scala": r"^\s*(?:(?:private|protected|final|sealed|abstract|override|implicit|case|lazy|inline)(?:\[\w+\])?\s+)*(?:def\s+(?P<n>\w+)|(?:class|trait|object)\s+(?P<n2>\w+))",
    "dart": r"^\s*(?:abstract\s+|final\s+|base\s+|sealed\s+)*(?:class|mixin|enum|extension)\s+(?P<n>\w+)|^\s*(?:static\s+)?(?:Future<[^>]*>|[\w<>?]+)\s+(?P<n2>\w+)\s*\([^;]*\)\s*(?:async\s*)?\{\s*$",
    "elixir": r"^\s*(?:defp?|defmacrop?)\s+(?P<n>[\w?!]+)|^\s*defmodule\s+(?:\w+\.)*(?P<n2>\w+)",
    "lua": r"^\s*(?:local\s+)?function\s+(?:[\w.]+[.:])?(?P<n>\w+)",
    "bash": r"^\s*(?:function\s+(?P<n>[\w:-]+)|(?P<n2>[\w:-]+)\s*\(\)\s*\{?)",
    "zig": r"^\s*(?:pub\s+)?(?:export\s+|inline\s+)?fn\s+(?P<n>\w+)",
    "haskell": r"^(?:data|newtype|class|type)\s+(?:\([^)]*\)\s*=>\s*)?(?P<n>[A-Z]\w*)|^(?P<n2>[a-z_][\w']*)\s*::",
    "ocaml": r"^\s*(?:let\s+(?:rec\s+)?(?P<n>[a-z_][\w']*)\s+[^=]*=|(?:and)\s+(?P<n2>[a-z_][\w']*)\s+[^=]*=)",
    "r": r"^\s*(?P<n>[\w.]+)\s*(?:<-|=)\s*function\s*\(",
    "objc": r"^\s*@(?:interface|implementation|protocol)\s+(?P<n>\w+)|^[-+]\s*\([^)]*\)\s*(?P<n2>\w+)",
    "perl": r"^\s*sub\s+(?P<n>\w+)",
    "julia": r"^\s*(?:function\s+(?:\w+\.)*(?P<n>[\w!]+)|(?:mutable\s+)?struct\s+(?P<n2>\w+)|(?:abstract|primitive)\s+type\s+(?P<n3>\w+))",
}
DEFS["tsx"] = DEFS["typescript"]


def repos(group=None, names=None):
    out = []
    for line in open(REPOS_FILE):
        if line.strip() and not line.startswith("#"):
            g, name, langs, exts, url, sha = line.rstrip("\n").split("\t")
            if (not group or g == group) and (not names or name in names):
                out.append({"group": g, "name": name, "langs": langs.split(","), "exts": exts.split(","),
                            "url": url, "sha": sha})
    return out


def env_for(group, cbm=False):
    e = dict(os.environ)
    home = "%s/%s/%s" % (ROOT, "home-cbm" if cbm else "home", group)
    os.makedirs(home, exist_ok=True)
    c = ROOT + "/cache"
    e.update(HOME=home, NO_COLOR="1", CI="1", GOPATH=c + "/gopath", GOCACHE=c + "/gocache",
             GOMODCACHE=c + "/gomod", GOPROXY="off", GOFLAGS="-mod=mod", GOTOOLCHAIN="local",
             npm_config_cache=c + "/npm", npm_config_offline="true", COREPACK_HOME=c + "/corepack",
             CARGO_HOME=c + "/cargo", RUSTUP_HOME=os.environ.get("RUSTUP_HOME", c + "/rustup"),
             XDG_CACHE_HOME=home + "/.cache", XDG_DATA_HOME=home + "/.local/share",
             XDG_STATE_HOME=home + "/.local/state", XDG_CONFIG_HOME=home + "/.config",
             PIP_NO_INDEX="1", GRADLE_USER_HOME=c + "/gradle")
    if cbm:
        e["PATH"] = CBM_DIR + ":" + e.get("PATH", "")
    for k in ("ANTHROPIC_API_KEY", "OPENAI_API_KEY", "GEMINI_API_KEY", "GOOGLE_API_KEY"):
        e.pop(k, None)
    return e


# ---- running under a cap (as bench.py does) ---------------------------------

def descendants(pid):
    out = subprocess.run(["ps", "-axo", "pid=,ppid=,rss="], capture_output=True, text=True).stdout
    kids, rss = {}, {}
    for line in out.split("\n"):
        f = line.split()
        if len(f) == 3:
            kids.setdefault(int(f[1]), []).append(int(f[0]))
            rss[int(f[0])] = int(f[2])
    seen, todo = {}, [pid]
    while todo:
        x = todo.pop()
        if x not in seen:
            seen[x] = rss.get(x, 0)
            todo += kids.get(x, [])
    return seen


def run_capped(argv, cwd, env, cap, log, stdout_to=None):
    """argv under /usr/bin/time -l. rss_mb is the larger of the timer's figure
    (the biggest single process) and the peak of the process tree's summed
    resident memory, sampled five times a second."""
    timer = ["/usr/bin/time", "-l"] if sys.platform == "darwin" else ["/usr/bin/time", "-v"]
    load = [round(x, 1) for x in os.getloadavg()]
    t = time.perf_counter()
    with open(log, "ab") as lf:
        lf.write(("\n$ " + " ".join(argv) + "\n").encode())
        lf.flush()
        out = open(stdout_to, "wb") if stdout_to else lf
        p = subprocess.Popen(timer + argv, cwd=cwd, env=env, stdin=subprocess.DEVNULL, stdout=out,
                             stderr=subprocess.PIPE, start_new_session=True)
        peak, err, status = 0.0, b"", None
        while status is None:
            try:
                _, err = p.communicate(timeout=0.2)
                status = "OK" if p.returncode == 0 else "ERROR(exit %d)" % p.returncode
            except subprocess.TimeoutExpired:
                peak = max(peak, sum(descendants(p.pid).values()) / 1e3)
                if time.perf_counter() - t > cap:
                    for x in descendants(p.pid):
                        try:
                            os.kill(x, signal.SIGKILL)
                        except OSError:
                            pass
                    _, err = p.communicate()
                    status = "TIMEOUT(>%ds)" % cap
        wall = time.perf_counter() - t
        lf.write(err)
        if stdout_to:
            out.close()
    err = err.decode(errors="replace")
    rss = 0.0
    m = re.search(r"(\d+)\s+maximum resident set size", err)
    if m:
        rss = int(m.group(1)) / 1e6
    m = re.search(r"Maximum resident set size \(kbytes\): (\d+)", err)
    if m:
        rss = int(m.group(1)) / 1e3
    tail = [l for l in err.split("\n") if l.strip() and not re.match(r"^\s+\d", l)][-6:]
    return {"status": status, "wall_s": round(wall, 2), "rss_mb": round(max(rss, peak), 1),
            "rss_rusage_mb": round(rss, 1), "rss_tree_mb": round(peak, 1), "load_1_5_15": load,
            "cmd": " ".join([os.path.basename(argv[0])] + argv[1:]), "stderr_tail": tail}


def fresh_copy(r, tag):
    d = "%s/work/%s/%s-%s" % (ROOT, r["group"], r["name"], tag)
    shutil.rmtree(d, ignore_errors=True)
    os.makedirs(os.path.dirname(d), exist_ok=True)
    subprocess.run(["cp", "-R", "%s/repos/%s" % (ROOT, r["name"]), d], check=True)
    return os.path.realpath(d)


def copy_of(r, tag):
    return os.path.realpath("%s/work/%s/%s-%s" % (ROOT, r["group"], r["name"], tag))


def tracked(copy):
    return subprocess.run(["git", "ls-files"], cwd=copy, capture_output=True, text=True).stdout.split("\n")[:-1]


def lang_files(copy, r):
    return [f for f in tracked(copy) if f.endswith(tuple(r["exts"])) and os.path.isfile(os.path.join(copy, f))]


def result_path(r, suffix=".json"):
    d = "%s/results-%s" % (ROOT, r["group"])
    os.makedirs(d, exist_ok=True)
    return "%s/%s%s" % (d, r["name"], suffix)


def save(r, data):
    path = result_path(r)
    old = json.load(open(path)) if os.path.exists(path) else {}
    old.update(repo={k: r[k] for k in ("name", "url", "sha", "langs", "exts", "group")})
    old.update(data)
    json.dump(old, open(path, "w"), indent=1, sort_keys=True)


def rows(db, sql, args=()):
    """Reads through a private copy, so the tool's own files are never touched."""
    d = tempfile.mkdtemp(prefix="langsweep-")
    try:
        for suf in ("", "-wal", "-shm"):
            if os.path.exists(db + suf):
                shutil.copy(db + suf, d + "/x.db" + suf)
        con = sqlite3.connect(d + "/x.db")
        try:
            return con.execute(sql, args).fetchall()
        finally:
            con.close()
    finally:
        shutil.rmtree(d, ignore_errors=True)


def gl_db(copy):
    return copy + "/.graphlume/index.db"


RUN = "(SELECT max(id) FROM index_runs WHERE committed = 1)"


def in_langs(r, col="f.language"):
    return "%s IN (%s)" % (col, ",".join("'%s'" % l for l in r["langs"]))


def index_stats(db, r, copy):
    """What the index holds for the repository's language."""
    L = in_langs(r)
    on_disk = lang_files(copy, r)
    loc = 0
    for f in on_disk:
        with open(os.path.join(copy, f), "rb") as fh:
            loc += fh.read().count(b"\n")
    indexed = rows(db, "SELECT f.path, f.language, f.parse_status, ifnull(f.parse_error,'') FROM files f "
                       "WHERE f.index_run_id = " + RUN)
    by_path = {p: (lang, st, err) for p, lang, st, err in indexed}
    missing = sorted(f for f in on_disk if f not in by_path)
    other_lang = sorted("%s (%s)" % (f, by_path[f][0]) for f in on_disk if f in by_path and by_path[f][0] not in r["langs"])
    not_ok = sorted("%s: %s %s" % (p, st, err[:120]) for p, (lang, st, err) in by_path.items()
                    if lang in r["langs"] and st != "ok")
    edges = rows(db, "SELECT k.name, e.confidence, count(*) FROM edges e JOIN edge_kinds k ON k.id = e.kind_id "
                     "JOIN symbols s ON s.id = e.src_id JOIN files f ON f.id = s.file_id "
                     "WHERE e.index_run_id = %s AND %s GROUP BY 1, 2" % (RUN, L))
    ek, ec = {}, {}
    for k, c, n in edges:
        ek.setdefault(k, {})[c] = n
        ec[c] = ec.get(c, 0) + n
    refs = rows(db, "SELECT sr.kind, sr.resolution, sr.external, count(*) FROM symbol_references sr "
                    "JOIN files f ON f.id = sr.file_id WHERE sr.index_run_id = %s AND %s GROUP BY 1, 2, 3" % (RUN, L))
    res, calls, ext_calls = {}, {}, 0
    for kind, resolution, external, n in refs:
        res[resolution] = res.get(resolution, 0) + n
        if kind.startswith("reference.call"):
            calls[resolution] = calls.get(resolution, 0) + n
            if external and resolution != "resolved":
                ext_calls += n
    # A call edge whose evidence line is not inside its caller symbol cannot have that caller.
    outside = {}
    for conf, bad, n in rows(db, """
            SELECT e.confidence,
                   s.kind <> 'file' AND (s.file_id <> e.evidence_file_id OR e.evidence_line < s.start_line
                                         OR e.evidence_line > s.end_line), count(*)
              FROM edges e JOIN edge_kinds k ON k.id = e.kind_id JOIN symbols s ON s.id = e.src_id
              JOIN files f ON f.id = e.evidence_file_id
             WHERE k.name = 'CALLS' AND e.index_run_id = %s AND %s GROUP BY 1, 2""" % (RUN, L)):
        o = outside.setdefault(conf, {"outside": 0, "total": 0})
        o["total"] += n
        o["outside"] += n if bad else 0
    return {
        "call_edges_site_outside_caller_range": outside,
        "files_on_disk": len(on_disk), "loc_on_disk": loc,
        "files_indexed": sum(1 for f in on_disk if f in by_path and by_path[f][0] in r["langs"]),
        "files_indexed_any_path": sum(1 for p, v in by_path.items() if v[0] in r["langs"]),
        "files_missing": missing[:50], "files_missing_count": len(missing),
        "files_other_language": other_lang[:50], "files_other_language_count": len(other_lang),
        "files_not_ok": not_ok[:50], "files_not_ok_count": len(not_ok),
        "files_all_languages": dict(rows(db, "SELECT language, count(*) FROM files WHERE index_run_id = %s GROUP BY 1" % RUN)),
        "symbols_by_kind": dict(rows(db, "SELECT s.kind, count(*) FROM symbols s JOIN files f ON f.id = s.file_id "
                                         "WHERE s.index_run_id = %s AND %s GROUP BY 1" % (RUN, L))),
        "references_total": sum(res.values()), "references_by_resolution": res,
        "call_references_by_resolution": calls, "call_references_unbound_marked_external": ext_calls,
        "edges_by_kind": ek, "edges_by_confidence": ec,
        "index_mb": round(sum(os.path.getsize(p) for p in glob.glob(gl_db(copy) + "*")) / 1e6, 1),
    }


def restat(r):
    """Recomputes the index statistics of A and B from the copies already built."""
    path = result_path(r)
    doc = json.load(open(path)) if os.path.exists(path) else {}
    for key, tag in (("A_treesitter", "ts"), ("B_compiler", "cc")):
        if key in doc and os.path.exists(gl_db(copy_of(r, tag))):
            doc[key].update(index_stats(gl_db(copy_of(r, tag)), r, copy_of(r, tag)))
            save(r, {key: doc[key]})


# ---- A and B -------------------------------------------------------------------

def step_ts(r, env):
    copy = fresh_copy(r, "ts")
    log = result_path(r, ".log")
    run = run_capped([GL, "index", "--full", "-q"], copy, env, INDEX_CAP, log)
    out = {"index": run, "commit": subprocess.run(["git", "rev-parse", "HEAD"], cwd=copy, capture_output=True,
                                                   text=True).stdout.strip()}
    if run["status"] == "OK":
        out.update(index_stats(gl_db(copy), r, copy))
    save(r, {"A_treesitter": out})
    print("A %-12s %-14s %6.1fs rss=%6.1fMB files=%s/%s" % (r["name"], run["status"], run["wall_s"], run["rss_mb"],
          out.get("files_indexed"), out.get("files_on_disk")), flush=True)


def step_cc(r, env):
    copy = fresh_copy(r, "cc")
    log = result_path(r, ".log")
    idx = run_capped([GL, "index", "--full", "-q"], copy, env, INDEX_CAP, log)
    out = {"index": idx}
    if idx["status"] == "OK":
        plan = subprocess.run([GL, "indexers", "list"], cwd=copy, env=env, capture_output=True, text=True)
        out["indexers_list"] = (plan.stdout + plan.stderr).strip().split("\n")
        js = result_path(r, ".resolve.json")
        run = run_capped([GL, "resolve", "--foreground", "--json"], copy, env, RESOLVE_CAP, log, stdout_to=js)
        out["resolve"] = run
        try:
            doc = json.load(open(js))
            out["resolve_report"] = {k: doc.get(k) for k in ("compiler_indexers", "go_types", "edges_by_confidence",
                                                             "edges_total", "notes", "warnings", "scip") if k in doc}
        except Exception as e:  # the report is evidence, not a requirement
            out["resolve_report_error"] = "%s: %s" % (type(e).__name__, str(e)[:200])
        if run["status"] == "OK":
            db = gl_db(copy)
            out.update(index_stats(db, r, copy))
            out["compiler_coverage_by_tool"] = dict(rows(db, "SELECT tool, count(*) FROM compiler_coverage "
                                                             "WHERE index_run_id = %s GROUP BY 1" % RUN))
            out["withdrawn_by_reason"] = dict(rows(db, "SELECT reason, count(*) FROM edge_withdrawals "
                                                       "WHERE index_run_id = %s GROUP BY 1" % RUN))
            out["exact_raised_from_heuristic"] = rows(db, "SELECT count(*) FROM edges WHERE index_run_id = %s "
                                                          "AND confidence = 'exact' AND prior_confidence <> ''" % RUN)[0][0]
            out["exact_new"] = rows(db, "SELECT count(*) FROM edges WHERE index_run_id = %s "
                                        "AND confidence = 'exact' AND prior_confidence = ''" % RUN)[0][0]
    save(r, {"B_compiler": out})
    rr = out.get("resolve", {})
    print("B %-12s %-14s %6.1fs rss=%6.1fMB exact=%s" % (r["name"], rr.get("status", idx["status"]),
          rr.get("wall_s", 0), rr.get("rss_mb", 0), out.get("edges_by_confidence", {}).get("exact", 0)), flush=True)


# ---- C --------------------------------------------------------------------------

CALLS_SQL = """
    SELECT COALESCE(ef.path, e.evidence_path, ''), e.evidence_line, df.path, d.name, d.start_line, e.confidence,
           sf.path, CASE WHEN s.kind = 'file' THEN '<module>' ELSE s.name END, s.start_line, ifnull(ef.language, ''),
           (SELECT x.name FROM edge_sources x WHERE x.id = e.source_id)
      FROM edges e JOIN edge_kinds k ON k.id = e.kind_id
      JOIN symbols s ON s.id = e.src_id JOIN files sf ON sf.id = s.file_id
      JOIN symbols d ON d.id = e.dst_id JOIN files df ON df.id = d.file_id
      LEFT JOIN files ef ON ef.id = e.evidence_file_id
     WHERE k.name = 'CALLS' AND e.index_run_id = """ + RUN


def call_edges(db):
    """[{site:(file,line), callee:(file,name,line), caller:(file,name,line), conf, lang}]"""
    return [{"site": (a, b), "callee": (c, d, e), "conf": f, "caller": (g, h, i), "lang": j, "source": k}
            for a, b, c, d, e, f, g, h, i, j, k in rows(db, CALLS_SQL)]


def bare(name):
    return re.split(r"[.:#/]", (name or "").replace("::", "."))[-1].strip("()* ")


def pct(a, b):
    return round(100.0 * a / b, 1) if b else None


def withdrawn_calls(db):
    """Heuristic call edges the compiler pass removed as proved false:
    {((file, line), (callee file, callee name, callee start line))}."""
    return {((a, b), (c, d, e)) for a, b, c, d, e in rows(db, """
        SELECT w.evidence_file, w.evidence_line, df.path, d.name, d.start_line
          FROM edge_withdrawals w JOIN symbols d ON d.id = w.dst_id JOIN files df ON df.id = d.file_id
         WHERE w.kind = 'CALLS' AND w.index_run_id = """ + RUN)}


def agreement(heur, proved, r, withdrawn=()):
    """Heuristic call edges against compiler-proven call edges.

    An edge is (evidence file, evidence line, callee file, callee name, callee
    start line). TRUTH is every CALLS edge whose source is the compiler in the
    index after resolve, in a file of the repository's language: the edges of
    confidence 'exact', and the ones the compiler pass stores at 'high' because
    it proved the callee but could not name the calling symbol (it attributes
    them to the file). The heuristic set is every CALLS edge of the index
    before resolve.

      recall          |heuristic AND truth| / |truth|
      precision_site  of the heuristic edges for which the compiler proved a
                      call to a callee OF THE SAME NAME on the same (file,
                      line), plus the heuristic edges the compiler withdrew as
                      proved false: the share that are in truth. Same line and
                      same name is how one call site is recognised; a line
                      where the compiler proved only other calls says nothing
                      about this one (an imported index does not prove every
                      call on a line).
      precision_file  of the heuristic edges in a file where the compiler proved
                      at least one call: the share that are in truth. A lower
                      bound: a call the compiler did not prove (a dynamic call,
                      a file it could not type) counts against the heuristic.
      caller_agreement  of the edges in both whose compiler edge is 'exact': the
                      share whose caller symbol (file, name, start line) is the
                      same. A disagreement says the two differ, not which is right.
    """
    T = {}
    for e in proved:
        if e["source"] == "compiler" and e["lang"] in r["langs"]:
            T[(e["site"], e["callee"])] = e
    H = {}
    for e in heur:
        H[(e["site"], e["callee"])] = e
    sites = {k[0] for k in T}
    files = {s[0] for s in sites}
    both = [k for k in H if k in T]
    wd = [k for k in H if k in withdrawn and k not in T]
    named = {(k[0], k[1][1]) for k in T}
    h_site = [k for k in H if (k[0], k[1][1]) in named or k in withdrawn]
    h_file = [k for k in H if k[0][0] in files]
    by_conf = {}
    for k in h_site:
        c = by_conf.setdefault(H[k]["conf"], [0, 0])
        c[0] += k in T
        c[1] += 1
    both_exact = [k for k in both if T[k]["conf"] == "exact"]
    same_caller = sum(1 for k in both_exact if H[k]["caller"] == T[k]["caller"])
    wrong_caller = [k for k in both_exact if H[k]["caller"] != T[k]["caller"]]
    fp = sorted(k for k in h_site if k not in T)
    fn = sorted(k for k in T if k not in H)
    # a miss where the heuristic bound the same line to another callee of the same name is a wrong pick;
    # one where it bound nothing of that name is an unbound call
    names_at = {}
    for k in H:
        names_at.setdefault(k[0], set()).add(k[1][1])
    fn_wrong_pick = sum(1 for k in fn if k[1][1] in names_at.get(k[0], ()))
    rng = random.Random(SEED)

    def show(keys, n=25):
        keys = list(keys)
        rng.shuffle(keys)
        return ["%s:%d -> %s (%s:%d)" % (k[0][0], k[0][1], k[1][1], k[1][0], k[1][2]) for k in sorted(keys[:n])]
    return {
        "definition": " ".join(agreement.__doc__.split()),
        "truth_edges": len(T), "truth_edges_exact": sum(1 for e in T.values() if e["conf"] == "exact"),
        "truth_edges_caller_not_named": sum(1 for e in T.values() if e["conf"] != "exact"), "truth_sites": len(sites), "truth_files": len(files),
        "heuristic_edges_total": len(H), "heuristic_edges_on_truth_sites": len(h_site),
        "heuristic_edges_on_truth_lines": sum(1 for k in H if k[0] in sites),
        "heuristic_edges_in_truth_files": len(h_file), "in_both": len(both),
        "recall_pct": pct(len(both), len(T)), "precision_site_pct": pct(len(both), len(h_site)),
        "precision_file_pct": pct(len(both), len(h_file)),
        "precision_site_by_confidence": {c: {"correct": v[0], "total": v[1], "pct": pct(v[0], v[1])}
                                         for c, v in by_conf.items()},
        "caller_agreement_pct": pct(same_caller, len(both_exact)), "caller_compared": len(both_exact),
        "caller_disagreements": len(wrong_caller),
        "caller_disagreement_examples": ["%s:%d -> %s: heuristic caller %s@%d, compiler caller %s@%d" % (
            k[0][0], k[0][1], k[1][1], H[k]["caller"][1], H[k]["caller"][2], T[k]["caller"][1], T[k]["caller"][2])
            for k in sorted(wrong_caller)[:25]],
        "heuristic_edges_withdrawn_by_compiler": len(wd),
        "false_positive_on_truth_sites": len(fp), "false_positive_examples": show(fp),
        "missed": len(fn), "missed_wrong_pick_same_name": fn_wrong_pick,
        "missed_unbound": len(fn) - fn_wrong_pick, "missed_examples": show(fn),
    }


def edge_level(edges, truth_edges, files):
    """The coarser comparison a tool with no call-site line can take part in.
    With the caller: an edge is (caller file, bare caller name, callee file,
    bare callee name) and truth is the compiler's 'exact' call edges. Without
    it: (caller file, callee file, bare callee name) and truth is every call
    edge the compiler produced. Precision counts only edges whose caller file
    holds at least one truth edge."""
    T = set(truth_edges)
    X = {e for e in edges if e[0] in files}
    return {"edges_total": len(set(edges)), "edges_in_truth_files": len(X), "truth_edges": len(T),
            "in_both": len(X & T), "precision_pct": pct(len(X & T), len(X)), "recall_pct": pct(len(X & T), len(T))}


def edge_keys(es, truth=None, langs=None):
    """truth: None (every edge), 'exact', or 'compiler'."""
    return [(e["caller"][0], e["caller"][1] if e["caller"][1] == MODULE else bare(e["caller"][1]),
             e["callee"][0], bare(e["callee"][1])) for e in es
            if (truth is None or (truth == "exact" and e["conf"] == "exact") or
                (truth == "compiler" and e["source"] == "compiler")) and (langs is None or e["lang"] in langs)]


def no_caller(keys):
    return [(a, c, d) for a, _, c, d in keys]


def edge_level_both(keys, proved, r):
    te, tc = edge_keys(proved, "exact", r["langs"]), no_caller(edge_keys(proved, "compiler", r["langs"]))
    return {"with_caller": edge_level(keys, te, {k[0] for k in te}) if te else None,
            "without_caller": edge_level(no_caller(keys), tc, {k[0] for k in tc}) if tc else None}


def step_agree(r, env):
    a, b = gl_db(copy_of(r, "ts")), gl_db(copy_of(r, "cc"))
    if not (os.path.exists(a) and os.path.exists(b)):
        save(r, {"C_agreement": {"status": "SKIPPED(no index for both copies)"}})
        return
    heur, proved = call_edges(a), call_edges(b)
    out = agreement(heur, proved, r, withdrawn_calls(b))
    out["status"] = "OK" if out["truth_edges"] else "NO_COMPILER_EDGES"
    out["edge_level_graphlume_heuristic"] = edge_level_both(edge_keys(heur), proved, r)
    save(r, {"C_agreement": out})
    print("C %-12s truth=%d heuristic=%d recall=%s%% precision(site)=%s%% precision(file)=%s%% caller=%s%%" % (
        r["name"], out["truth_edges"], out["heuristic_edges_total"], out["recall_pct"], out["precision_site_pct"],
        out["precision_file_pct"], out["caller_agreement_pct"]), flush=True)


# ---- D --------------------------------------------------------------------------

def src_line(copy, path, n, around=0):
    try:
        lines = open(os.path.join(copy, path), errors="replace").read().split("\n")
    except OSError:
        return ["<unreadable %s>" % path]
    return ["%6d%s %s" % (i, ">" if i == n else " ", lines[i - 1][:200])
            for i in range(max(1, n - around), min(len(lines), n + around) + 1)]


def step_sample(r, env):
    copy = copy_of(r, "ts")
    db = gl_db(copy)
    if not os.path.exists(db):
        save(r, {"D_sample": {"status": "SKIPPED(no heuristic index)"}})
        return
    q = rows(db, """
        SELECT ef.path, e.evidence_line, e.evidence_col, e.confidence, s.kind, s.fqn, sf.path, s.start_line, s.end_line,
               d.kind, d.fqn, df.path, d.start_line
          FROM edges e JOIN edge_kinds k ON k.id = e.kind_id
          JOIN symbols s ON s.id = e.src_id JOIN files sf ON sf.id = s.file_id
          JOIN symbols d ON d.id = e.dst_id JOIN files df ON df.id = d.file_id
          JOIN files f ON f.id = e.evidence_file_id JOIN files ef ON ef.id = e.evidence_file_id
         WHERE k.name = 'CALLS' AND e.index_run_id = %s AND %s
         ORDER BY ef.path, e.evidence_line, e.evidence_col, s.fqn, d.fqn, df.path, d.start_line""" % (RUN, in_langs(r)))
    rng = random.Random(SEED)
    picks = rng.sample(q, min(25, len(q)))
    txt = ["# %s: %d call edges drawn from %d (seed %d), index before resolve" % (r["name"], len(picks), len(q), SEED), ""]
    edges = []
    for i, (ep, el, ecol, conf, sk, sfqn, sp, ss, se, dk, dfqn, dp, ds) in enumerate(picks, 1):
        inside = sp == ep and (sk == "file" or ss <= el <= se)
        edges.append({"n": i, "site": "%s:%d" % (ep, el), "confidence": conf, "caller": "%s %s (%s:%d-%d)" % (sk, sfqn, sp, ss, se),
                      "callee": "%s %s (%s:%d)" % (dk, dfqn, dp, ds), "site_inside_caller_range": inside})
        txt += ["## E%d  %s:%d  [%s]%s" % (i, ep, el, conf, "" if inside else "  SITE OUTSIDE CALLER RANGE"),
                "caller: %s %s  %s:%d-%d" % (sk, sfqn, sp, ss, se)] + src_line(copy, sp, ss) + \
               src_line(copy, ep, el) + ["callee: %s %s  %s:%d" % (dk, dfqn, dp, ds)] + src_line(copy, dp, ds) + [""]
    # definitions: lines that open a definition, drawn from the source, then looked up in the index
    cands = []
    for f in sorted(lang_files(copy, r)):
        lang = rows_lang(db, f)
        pat = DEFS.get(lang) or DEFS.get(r["langs"][0])
        if not pat:
            continue
        try:
            lines = open(os.path.join(copy, f), errors="replace").read().split("\n")
        except OSError:
            continue
        for n, line in enumerate(lines, 1):
            m = re.match(pat, line)
            if m:
                name = next((v for v in m.groupdict().values() if v), None)
                if name:
                    cands.append((f, n, name, line.strip()[:160]))
    dpicks = rng.sample(cands, min(10, len(cands)))
    defs = []
    txt += ["# %d definitions drawn from %d definition lines the pattern matched" % (len(dpicks), len(cands)), ""]
    for i, (f, n, name, line) in enumerate(dpicks, 1):
        hit = rows(db, "SELECT s.kind, s.fqn, s.start_line FROM symbols s JOIN files f ON f.id = s.file_id "
                       "WHERE s.index_run_id = %s AND f.path = ? AND s.name = ? AND s.start_line BETWEEN ? AND ? "
                       "ORDER BY abs(s.start_line - ?) LIMIT 1" % RUN, (f, name, n - 5, n + 2, n))
        defs.append({"n": i, "at": "%s:%d" % (f, n), "name": name, "line": line, "indexed": bool(hit),
                     "symbol": "%s %s @%d" % hit[0] if hit else None})
        txt.append("D%d  %s:%d  %s   -> %s\n      %s" % (i, f, n, name, ("%s %s @%d" % hit[0]) if hit else "NOT IN INDEX", line))
    open(result_path(r, ".sample.txt"), "w").write("\n".join(txt) + "\n")
    save(r, {"D_sample": {"status": "OK", "seed": SEED, "population_call_edges": len(q), "edges": edges,
                          "definition_lines_matched": len(cands), "definitions": defs,
                          "definitions_indexed": sum(d["indexed"] for d in defs),
                          "sample_file": result_path(r, ".sample.txt")}})
    print("D %-12s %d edges, %d/%d definitions indexed -> %s" % (r["name"], len(picks), sum(d["indexed"] for d in defs),
          len(defs), result_path(r, ".sample.txt")), flush=True)


_LANG = {}


def rows_lang(db, path):
    if db not in _LANG:
        _LANG[db] = dict(rows(db, "SELECT path, language FROM files WHERE index_run_id = " + RUN))
    return _LANG[db].get(path, "")


# ---- E --------------------------------------------------------------------------

def cbm_project(copy):
    return os.path.realpath(copy).strip("/").replace("/", "-").replace(".", "-")


def cbm_stop(env):
    """Stops the daemon this HOME started, and only that one: other runs on the
    machine may have their own."""
    subprocess.run(["codebase-memory-mcp", "daemon", "stop"], env=env, capture_output=True, timeout=30)
    ps = subprocess.run(["ps", "eww", "-axo", "pid=,command="], capture_output=True, text=True).stdout
    for line in ps.split("\n"):
        if "codebase-memory-mcp" in line and "HOME=" + env["HOME"] + " " in line + " ":
            try:
                os.kill(int(line.split()[0]), signal.SIGKILL)
            except (OSError, ValueError):
                pass
    time.sleep(0.5)


def cbm_export(r, env, copy, out):
    """cbm's call edges from its own database, and the edge-level comparison."""
    dbs = glob.glob("%s/.cache/codebase-memory-mcp/%s.db" % (env["HOME"], cbm_project(copy)))
    if not dbs:
        return
    try:
        out["nodes_by_label"] = dict(rows(dbs[0], "SELECT label, count(*) FROM nodes GROUP BY 1"))
        out["edges_by_type"] = dict(rows(dbs[0], "SELECT type, count(*) FROM edges GROUP BY 1"))
        es = rows(dbs[0], "SELECT s.file_path, s.name, d.file_path, d.name FROM edges e "
                          "JOIN nodes s ON s.id = e.source_id JOIN nodes d ON d.id = e.target_id WHERE e.type = 'CALLS'")
        keys = [((a or "").lstrip("./"), bare(b), (c or "").lstrip("./"), bare(d)) for a, b, c, d in es]
        out["call_edges"] = len(es)
        b = gl_db(copy_of(r, "cc"))
        if os.path.exists(b):
            out["edge_level_vs_compiler"] = edge_level_both(keys, call_edges(b), r)
    except Exception as e:
        out["export_error"] = "%s: %s" % (type(e).__name__, str(e)[:200])


def step_cbmedges(r, env_unused):
    """Recomputes the export and comparison from the database step cbm left."""
    path = result_path(r)
    out = (json.load(open(path)) if os.path.exists(path) else {}).get("E_cbm")
    if not out:
        return
    for k in ("export_error", "edge_level_vs_compiler", "edge_level_note"):
        out.pop(k, None)
    cbm_export(r, env_for(r["group"], cbm=True), copy_of(r, "cbm"), out)
    save(r, {"E_cbm": out})


def step_cbm(r, env_unused):
    env = env_for(r["group"], cbm=True)
    copy = fresh_copy(r, "cbm")
    log = result_path(r, ".log")
    cbm_stop(env)
    pat = "%s/.cache/codebase-memory-mcp/%s.db*" % (env["HOME"], cbm_project(copy))
    for p in glob.glob(pat):
        os.remove(p)
    run = run_capped(["codebase-memory-mcp", "cli", "--quiet", "index_repository", json.dumps({"repo_path": copy})],
                     copy, env, INDEX_CAP, log)
    out = {"index": run, "files_tracked": len(tracked(copy))}
    out["index_mb"] = round(sum(os.path.getsize(p) for p in glob.glob(pat)) / 1e6, 1)
    if run["status"] == "OK" and not [p for p in glob.glob(pat) if p.endswith(".db")]:
        out["index"]["status"] = "ERROR(no database written)"
    cbm_export(r, env, copy, out)
    cbm_stop(env)
    save(r, {"E_cbm": out})
    print("E %-12s %-14s %6.1fs rss=%6.1fMB calls=%s" % (r["name"], out["index"]["status"], run["wall_s"], run["rss_mb"],
          out.get("call_edges")), flush=True)


# ---- commands ---------------------------------------------------------------------

def cmd_clone(rs):
    os.makedirs(ROOT + "/repos", exist_ok=True)
    for r in rs:
        d = "%s/repos/%s" % (ROOT, r["name"])
        if not os.path.isdir(d):
            subprocess.run(["git", "init", "-q", d], check=True)
            subprocess.run(["git", "-C", d, "remote", "add", "origin", r["url"]], check=True)
            subprocess.run(["git", "-C", d, "fetch", "-q", "--depth", "1", "origin", r["sha"]], check=True)
            subprocess.run(["git", "-C", d, "checkout", "-q", "FETCH_HEAD"], check=True)
        head = subprocess.run(["git", "-C", d, "rev-parse", "HEAD"], capture_output=True, text=True).stdout.strip()
        print("%-14s %s %s" % (r["name"], head, "OK" if head == r["sha"] else "SHA MISMATCH (pinned %s)" % r["sha"]))


def cmd_table(rs):
    def g(d, *ks):
        for k in ks:
            d = (d or {}).get(k) if isinstance(d, dict) else None
        return "-" if d is None else d
    docs = [json.load(open(result_path(r))) for r in rs if os.path.exists(result_path(r))]
    print("| repo | lang | files disk | LOC | files indexed | not ok | wall s | RSS MB | load | symbols | refs | resolved | ambiguous | unresolved | CALLS | EXTENDS | IMPLEMENTS |")
    print("|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|")
    for d in docs:
        a = d.get("A_treesitter", {})
        rr = a.get("references_by_resolution", {})
        ek = a.get("edges_by_kind", {})
        print("| %s | %s | %s | %s | %s | %s | %s | %s | %s | %s | %s | %s | %s | %s | %s | %s | %s |" % (
            d["repo"]["name"], ",".join(d["repo"]["langs"]), g(a, "files_on_disk"), g(a, "loc_on_disk"),
            g(a, "files_indexed"), g(a, "files_not_ok_count"), g(a, "index", "wall_s"), g(a, "index", "rss_mb"),
            g(a, "index", "load_1_5_15"), sum(a.get("symbols_by_kind", {}).values()), g(a, "references_total"),
            rr.get("resolved", 0), rr.get("ambiguous", 0), rr.get("unresolved", 0),
            sum(ek.get("CALLS", {}).values()), sum(ek.get("EXTENDS", {}).values()),
            sum(ek.get("IMPLEMENTS", {}).values())))
    print()
    print("| repo | resolve status | wall s | RSS MB | load | exact edges | raised | new | compiler coverage | withdrawn |")
    print("|---|---|---|---|---|---|---|---|---|---|")
    for d in docs:
        b = d.get("B_compiler", {})
        print("| %s | %s | %s | %s | %s | %s | %s | %s | %s | %s |" % (
            d["repo"]["name"], g(b, "resolve", "status"), g(b, "resolve", "wall_s"), g(b, "resolve", "rss_mb"),
            g(b, "resolve", "load_1_5_15"), b.get("edges_by_confidence", {}).get("exact", 0),
            g(b, "exact_raised_from_heuristic"), g(b, "exact_new"), g(b, "compiler_coverage_by_tool"),
            g(b, "withdrawn_by_reason")))
    print()
    print("| repo | truth edges (exact) | truth files | heuristic on truth sites | recall % | precision(site) % | precision(file) % | caller agreement % | missed: wrong pick / unbound |")
    print("|---|---|---|---|---|---|---|---|---|")
    for d in docs:
        c = d.get("C_agreement", {})
        print("| %s | %s (%s) | %s | %s | %s | %s | %s | %s | %s / %s |" % (
            d["repo"]["name"], g(c, "truth_edges"), g(c, "truth_edges_exact"), g(c, "truth_files"), g(c, "heuristic_edges_on_truth_sites"),
            g(c, "recall_pct"), g(c, "precision_site_pct"), g(c, "precision_file_pct"), g(c, "caller_agreement_pct"),
            g(c, "missed_wrong_pick_same_name"), g(c, "missed_unbound")))
    print()
    print("| repo | cbm status | wall s | RSS MB | load | index MB | call edges | file-level edges P % / R % (cbm) | file-level edges P % / R % (graphlume heuristic) |")
    print("|---|---|---|---|---|---|---|---|---|")
    for d in docs:
        e = d.get("E_cbm", {})
        print("| %s | %s | %s | %s | %s | %s | %s | %s / %s | %s / %s |" % (
            d["repo"]["name"], g(e, "index", "status"), g(e, "index", "wall_s"), g(e, "index", "rss_mb"),
            g(e, "index", "load_1_5_15"), g(e, "index_mb"), g(e, "call_edges"),
            g(e, "edge_level_vs_compiler", "without_caller", "precision_pct"),
            g(e, "edge_level_vs_compiler", "without_caller", "recall_pct"),
            g(d, "C_agreement", "edge_level_graphlume_heuristic", "without_caller", "precision_pct"),
            g(d, "C_agreement", "edge_level_graphlume_heuristic", "without_caller", "recall_pct")))


STEPS = {"ts": step_ts, "cc": step_cc, "agree": step_agree, "sample": step_sample, "cbm": step_cbm,
         "cbmedges": step_cbmedges,
         "restat": lambda r, env: restat(r)}


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("cmd", choices=["clone", "run", "table"])
    ap.add_argument("--group")
    ap.add_argument("--repos")
    ap.add_argument("--steps", default="ts,cc,agree,sample,cbm")
    a = ap.parse_args()
    rs = repos(a.group, a.repos.split(",") if a.repos else None)
    if not rs:
        sys.exit("no repository matches (see %s)" % REPOS_FILE)
    if a.cmd == "clone":
        return cmd_clone(rs)
    if a.cmd == "table":
        return cmd_table(rs)
    for r in rs:
        env = env_for(r["group"])
        for s in a.steps.split(","):
            try:
                STEPS[s](r, env)
            except Exception as e:
                save(r, {"error_" + s: "%s: %s" % (type(e).__name__, str(e)[:300])})
                print("%s %-12s ERROR %s: %s" % (s, r["name"], type(e).__name__, str(e)[:200]), flush=True)


if __name__ == "__main__":
    main()
