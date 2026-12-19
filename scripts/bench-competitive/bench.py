#!/usr/bin/env python3
"""Competitive benchmark runner: GraphLume against other local code-graph MCP servers.

    bench.py cold    [--tools a,b] [--repos x,y]   suite 1: cold index time, peak RSS, disk
    bench.py incr    [--tools a,b] [--repos x,y]   suite 2: incremental scenarios A, B, C
    bench.py query   [--tools a,b] [--repos x,y]   suites 3 and 5: MCP latency and response size
    bench.py schema                                suite 5: tools/list size per server
    bench.py edges   [--tools a,b] [--repos x,y]   suite 4: dump each tool's call edges as TSV
    bench.py oracle  [--repos x,y]                 suite 4: the compiler's call edges for a repository
    bench.py crosslayer [--tools a,b]              suite 4: hand-verified cross-layer questions

Everything lives under $BENCH_ROOT (default /tmp/graphlume-competitive-bench):
repos/ (pinned clones), tools/ (competitors), bin/graphlume, work/ (scratch
copies, one per tool so no tool indexes another's database), results/ (JSON),
home/ (HOME for every tool, so nothing is written to the real home directory).

Every run has a wall-clock cap. A run that passes it is killed with its whole
process group and recorded as TIMEOUT; nothing is retried.
"""
import argparse
import glob
import json
import os
import re
import shutil
import signal
import sqlite3
import subprocess
import sys
import tempfile
import time

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
from mcpclient import MCPClient, MCPTimeout, result_text  # noqa: E402

ROOT = os.path.realpath(os.environ.get("BENCH_ROOT", "/tmp/graphlume-competitive-bench"))
REPOS = ["gitleaks", "prometheus", "fastapi", "trpc", "opentelemetry-demo"]
TOOLS = ["graphlume", "cbm", "codegraph", "gitnexus", "graphify", "repowise"]
COLD_CAP = int(os.environ.get("BENCH_COLD_CAP", "300"))
INCR_CAP = int(os.environ.get("BENCH_INCR_CAP", "120"))
QUERY_CAP = float(os.environ.get("BENCH_QUERY_CAP", "60"))
T = ROOT + "/tools"
GL = ROOT + "/bin/graphlume"

SYMBOLS = {
    "gitleaks": ["DetectString", "NewDetector", "shannonEntropy", "DetectGit", "Translate"],
    "prometheus": ["ParseExpr", "NewEngine", "NewManager", "ApplyConfig", "FromStrings"],
    "fastapi": ["get_openapi", "solve_dependencies", "jsonable_encoder", "get_dependant",
                "request_validation_exception_handler"],
    "trpc": ["createTRPCClient", "httpBatchLink", "getTRPCErrorFromUnknown", "getHTTPStatusCode",
             "callProcedure"],
    "opentelemetry-demo": ["PlaceOrder", "GetQuote", "ListRecommendations", "chargeCard",
                           "prepareOrderItemsAndShippingQuoteFromCart"],
}


def env_for(tool, copy):
    e = dict(os.environ)
    e["HOME"] = ROOT + "/home"
    e["PATH"] = ":".join([T + "/uvbin", T + "/gitnexus/node_modules/.bin", T + "/cbm", T + "/codegraph",
                          e.get("PATH", "")])
    e["NO_COLOR"] = "1"
    e["CI"] = "1"
    for k in ("ANTHROPIC_API_KEY", "OPENAI_API_KEY", "GEMINI_API_KEY", "GOOGLE_API_KEY"):
        e.pop(k, None)  # AST mode only: no model may be reached
    if tool == "gitnexus":
        e["GITNEXUS_HOME"] = os.path.dirname(copy) + "/.gitnexus-home-" + os.path.basename(copy)
    return e


def cbm_project(copy):
    return os.path.realpath(copy).strip("/").replace("/", "-").replace(".", "-")


def index_cmds(tool, copy):
    """Cold index: the steps a new user runs, in order."""
    return {
        "graphlume": [[GL, "index", "--full", "-q"]],
        "graphlume+resolve": [[GL, "index", "--full", "-q"], [GL, "resolve", "--foreground", "-q"]],
        "cbm": [["codebase-memory-mcp", "cli", "--quiet", "index_repository", json.dumps({"repo_path": copy})]],
        "codegraph": [["codegraph", "init", "."]],
        "gitnexus": [["gitnexus", "analyze", "."]],
        "graphify": [["graphify", "update", "."]],
        "repowise": [["repowise", "init", ".", "--no-prose", "--mode", "fast", "-y", "--no-agents",
                      "--no-claude-md", "--no-hook", "--no-distill-hook", "--no-editor-setup",
                      "--no-onboarding", "--no-codex"]],
    }[tool]


def update_cmds(tool, copy):
    return {
        "graphlume": [[GL, "index", "-q"]],
        "graphlume+resolve": [[GL, "index", "-q"]],
        "cbm": [["codebase-memory-mcp", "cli", "--quiet", "index_repository", json.dumps({"repo_path": copy})]],
        "codegraph": [["codegraph", "sync", "."]],
        "gitnexus": [["gitnexus", "analyze", "."]],
        "graphify": [["graphify", "update", "."]],
        "repowise": [["repowise", "update", "."]],
    }[tool]


def index_paths(tool, copy, env):
    base = tool.split("+")[0]
    if base == "cbm":  # one database per project under ~/.cache, named after the path
        return glob.glob("%s/.cache/codebase-memory-mcp/%s.db*" % (env["HOME"], cbm_project(copy)))
    if base == "gitnexus":
        return [copy + "/.gitnexus", env["GITNEXUS_HOME"]]
    return [copy + "/" + {"graphlume": ".graphlume", "codegraph": ".codegraph", "graphify": "graphify-out",
                          "repowise": ".repowise"}[base]]


def mcp_argv(tool, copy):
    return {
        "graphlume": [GL, "serve"],
        "cbm": ["codebase-memory-mcp"],
        "codegraph": ["codegraph", "serve", "--mcp", "-p", copy, "--no-watch"],
        "gitnexus": ["gitnexus", "mcp"],
        "graphify": ["graphify-mcp", copy + "/graphify-out/graph.json"],
        "repowise": ["repowise", "mcp", copy],
    }[tool.split("+")[0]]


def du(paths):
    n = 0
    for p in paths:
        if os.path.isfile(p):
            n += os.path.getsize(p)
        for d, _, fs in os.walk(p):
            for f in fs:
                try:
                    n += os.lstat(os.path.join(d, f)).st_size
                except OSError:
                    pass
    return n


def descendants(pid):
    """pid and every process below it, with resident kB. Followed by parent
    link, not process group: a worker that starts its own session is still
    the tool's memory."""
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


def tree_rss_mb(pid):
    return sum(descendants(pid).values()) / 1e3


def kill_tree(pid):
    for x in descendants(pid):
        try:
            os.kill(x, signal.SIGKILL)
        except OSError:
            pass


def run_capped(argv, cwd, env, cap, log):
    """Runs argv under /usr/bin/time; returns dict(status, wall_s, rss_mb).

    rss_mb is the larger of the timer's own figure (the biggest single
    process it waited for) and the peak of the whole process tree's summed
    resident memory, sampled five times a second."""
    timer = ["/usr/bin/time", "-l"] if sys.platform == "darwin" else ["/usr/bin/time", "-v"]
    t = time.perf_counter()
    with open(log, "ab") as lf:
        lf.write(("\n$ " + " ".join(argv) + "\n").encode())
        lf.flush()
        p = subprocess.Popen(timer + argv, cwd=cwd, env=env, stdin=subprocess.DEVNULL, stdout=lf,
                             stderr=subprocess.PIPE, start_new_session=True)
        peak, err, status = 0.0, b"", None
        while status is None:
            try:
                _, err = p.communicate(timeout=0.2)
                status = "OK" if p.returncode == 0 else "ERROR(exit %d)" % p.returncode
            except subprocess.TimeoutExpired:
                peak = max(peak, tree_rss_mb(p.pid))
                if time.perf_counter() - t > cap:
                    kill_tree(p.pid)
                    _, err = p.communicate()
                    status = "TIMEOUT(>%ds)" % cap
        wall = time.perf_counter() - t
        lf.write(err)
    err = err.decode(errors="replace")
    rss = 0.0
    m = re.search(r"(\d+)\s+maximum resident set size", err)
    if m:
        rss = int(m.group(1)) / 1e6
    m = re.search(r"Maximum resident set size \(kbytes\): (\d+)", err)
    if m:
        rss = int(m.group(1)) / 1e3
    if status.startswith("ERROR") and p.returncode in (-9, 137) or "Killed" in err[-200:]:
        status = "OOM/KILLED"
    return {"status": status, "wall_s": round(wall, 2), "rss_mb": round(max(rss, peak), 1),
            "rss_rusage_mb": round(rss, 1), "rss_tree_mb": round(peak, 1)}


def run_steps(cmds, cwd, env, cap, log):
    total = {"status": "OK", "wall_s": 0.0, "rss_mb": 0.0, "steps": []}
    for argv in cmds:
        left = cap - total["wall_s"]
        if left <= 0:
            total["status"] = "TIMEOUT(>%ds)" % cap
            break
        r = run_capped(argv, cwd, env, left, log)
        total["steps"].append({"cmd": os.path.basename(argv[0]) + " " + argv[1], **r})
        total["wall_s"] = round(total["wall_s"] + r["wall_s"], 2)
        total["rss_mb"] = max(total["rss_mb"], r["rss_mb"])
        if r["status"] != "OK":
            total["status"] = r["status"]
            break
    return total


def stop_daemons(tool, env):
    """codebase-memory-mcp leaves a daemon running that does the next index
    itself; a cold run must not inherit it (and its memory would go unseen)."""
    if tool == "cbm":
        subprocess.run(["codebase-memory-mcp", "daemon", "stop"], env=env, capture_output=True, timeout=30)
        subprocess.run(["pkill", "-f", "codebase-memory-mcp --cbm-daemon-internal"], capture_output=True)
        time.sleep(0.5)


def wipe_index(tool, copy, env):
    """An index kept outside the working copy (codebase-memory-mcp keys its
    database by path under ~/.cache) survives a fresh copy and would turn a
    cold build into a no-op update."""
    for p in index_paths(tool, copy, env):
        if os.path.isdir(p):
            shutil.rmtree(p, ignore_errors=True)
        elif os.path.exists(p):
            os.remove(p)


def fresh_copy(suite, tool, repo):
    d = "%s/work/%s/%s" % (ROOT, suite, tool.replace("+", "-"))
    copy = d + "/" + repo
    for junk in glob.glob(d + "/.*-" + repo) + [copy]:
        shutil.rmtree(junk, ignore_errors=True)
    os.makedirs(d, exist_ok=True)
    subprocess.run(["cp", "-R", "%s/repos/%s" % (ROOT, repo), copy], check=True)
    return os.path.realpath(copy)


def tracked(copy):
    return subprocess.run(["git", "ls-files"], cwd=copy, capture_output=True, text=True).stdout.split("\n")[:-1]


def save(name, data):
    os.makedirs(ROOT + "/results", exist_ok=True)
    path = "%s/results/%s.json" % (ROOT, name)
    old = {}
    if os.path.exists(path):
        old = json.load(open(path))
    old.update(data)
    json.dump(old, open(path, "w"), indent=1, sort_keys=True)


def load_avg():
    return round(os.getloadavg()[0], 1)


# ---- suite 1 ---------------------------------------------------------------

def suite_cold(tools, repos):
    for repo in repos:
        for tool in tools:
            copy = fresh_copy("cold", tool, repo)
            env = env_for(tool.split("+")[0], copy)
            nfiles = len(tracked(copy))
            log = "%s/logs/cold-%s-%s.log" % (ROOT, tool.replace("+", "-"), repo)
            open(log, "w").close()
            la = load_avg()
            stop_daemons(tool, env)
            wipe_index(tool, copy, env)
            r = run_steps(index_cmds(tool, copy), copy, env, COLD_CAP, log)
            r.update(files=nfiles, load_before=la,
                     files_per_s=round(nfiles / r["wall_s"], 1) if r["status"] == "OK" else None,
                     index_mb=round(du(index_paths(tool, copy, env)) / 1e6, 1))
            save("cold", {"%s|%s" % (tool, repo): r})
            print("cold %-18s %-19s %-14s %7.1fs rss=%7.1fMB index=%6.1fMB" % (
                tool, repo, r["status"], r["wall_s"], r["rss_mb"], r["index_mb"]), flush=True)


# ---- suite 2 ---------------------------------------------------------------

EXT = {"prometheus": ".go", "trpc": ".ts"}
BODY = {".go": "\t_ = 1 // bench edit\n", ".ts": "  void 0; // bench edit\n"}
SIG = {".go": "\n// BenchAddedExported was added by the benchmark.\nfunc BenchAddedExported%d(a int, b string) int { return a + len(b) }\n",
       ".ts": "\nexport function benchAddedExported%d(a: number, b: string): number {\n  return a + b.length;\n}\n"}
NEWFILE = {".go": "package benchsynthetic\n\n// Synth%d is synthetic file %d.\ntype Synth%d struct{ ID int }\n\nfunc (s *Synth%d) Get() int { return s.ID + %d }\n\nfunc Open%d(n int) *Synth%d { return &Synth%d{ID: n} }\n",
           ".ts": "export interface Synth%d { id: number }\n// synthetic file %d\nexport function get%d(s: Synth%d): number {\n  return s.id + %d;\n}\nexport function open%d(n: number): Synth%d {\n  return { id: n } as Synth%d;\n}\n"}


def core_files(copy, ext):
    """Deterministic: non-test source files, largest first."""
    fs = [f for f in tracked(copy) if f.endswith(ext) and "test" not in f.lower() and "/testdata/" not in f
          and not f.endswith(".d.ts") and "vendor/" not in f and "examples/" not in f]
    fs.sort(key=lambda f: (-os.path.getsize(os.path.join(copy, f)), f))
    return fs


def edit_body(path, ext):
    lines = open(path).read().split("\n")
    pat = re.compile(r"^func .*\{$" if ext == ".go" else r"^export (async )?function .*\{$")
    for i, l in enumerate(lines):
        if pat.match(l):
            lines.insert(i + 1, BODY[ext].rstrip("\n"))
            open(path, "w").write("\n".join(lines))
            return True
    return False


def suite_incr(tools, repos):
    for repo in repos:
        ext = EXT[repo]
        for tool in tools:
            copy = fresh_copy("incr", tool, repo)
            env = env_for(tool.split("+")[0], copy)
            log = "%s/logs/incr-%s-%s.log" % (ROOT, tool.replace("+", "-"), repo)
            open(log, "w").close()
            key = "%s|%s" % (tool, repo)
            stop_daemons(tool, env)
            wipe_index(tool, copy, env)
            cold = run_steps(index_cmds(tool, copy), copy, env, COLD_CAP, log)
            out = {"cold_rebuild": cold}
            if cold["status"] != "OK":
                save("incr", {key: out})
                print("incr %-18s %-12s cold %s: scenarios skipped" % (tool, repo, cold["status"]), flush=True)
                continue
            time.sleep(2.5)  # past any mtime-granularity window
            out["noop"] = run_steps(update_cmds(tool, copy), copy, env, INCR_CAP, log)
            files = core_files(copy, ext)
            target = next(f for f in files[5:] if edit_body(os.path.join(copy, f), ext))
            out["target_file"] = target
            out["A_body_edit"] = run_steps(update_cmds(tool, copy), copy, env, INCR_CAP, log)
            time.sleep(2.5)
            with open(os.path.join(copy, target), "a") as f:
                f.write(SIG[ext] % 0)
            out["B_signature_edit"] = run_steps(update_cmds(tool, copy), copy, env, INCR_CAP, log)
            time.sleep(2.5)
            os.makedirs(copy + "/benchsynthetic", exist_ok=True)
            for i in range(500):
                with open("%s/benchsynthetic/synth%03d%s" % (copy, i, ext), "w") as f:
                    f.write(NEWFILE[ext] % ((i,) * 8))
            for n, f in enumerate(files[10:15]):
                with open(os.path.join(copy, f), "a") as fh:
                    fh.write(SIG[ext] % (n + 1))
            os.remove(os.path.join(copy, files[20]))
            c = run_steps(update_cmds(tool, copy), copy, env, INCR_CAP, log)
            c["faster_than_cold"] = c["status"] == "OK" and c["wall_s"] < cold["wall_s"]
            out["C_500_file_subtree"] = c
            out["index_mb_after"] = round(du(index_paths(tool, copy, env)) / 1e6, 1)
            save("incr", {key: out})
            print("incr %-18s %-12s cold=%.1fs noop=%.2fs A=%s %.2fs B=%s %.2fs C=%s %.2fs rss=%.0fMB" % (
                tool, repo, cold["wall_s"], out["noop"]["wall_s"], out["A_body_edit"]["status"],
                out["A_body_edit"]["wall_s"], out["B_signature_edit"]["status"], out["B_signature_edit"]["wall_s"],
                c["status"], c["wall_s"], c["rss_mb"]), flush=True)


# ---- suites 3 and 5 ----------------------------------------------------------

def calls_for(tool, copy, sym):
    """The four standard questions, as each server's own tools phrase them.
    None means the server has no MCP tool for that question."""
    if tool == "graphlume":
        return {"definition": ("definition", {"name": sym}),
                "callers": ("callers", {"name": sym}),
                "impact": ("explore", {"name": sym}),
                "search": ("search", {"query": sym})}
    if tool == "graphlume-standard":
        return {"definition": ("definition", {"name": sym}),
                "callers": ("callers", {"name": sym}),
                "impact": ("impact", {"name": sym}),
                "search": ("search", {"query": sym})}
    if tool == "cbm":
        p = cbm_project(copy)
        return {"definition": ("search_graph", {"project": p, "name_pattern": "^%s$" % sym}),
                "callers": ("trace_path", {"project": p, "function_name": sym, "direction": "inbound", "depth": 1}),
                "impact": ("trace_path", {"project": p, "function_name": sym, "direction": "inbound", "depth": 2}),
                "search": ("search_graph", {"project": p, "query": sym})}
    if tool == "codegraph":
        return {"definition": ("codegraph_node", {"projectPath": copy, "symbol": sym}),
                "callers": ("codegraph_callers", {"projectPath": copy, "symbol": sym}),
                "impact": None,
                "search": ("codegraph_search", {"projectPath": copy, "query": sym})}
    if tool == "gitnexus":
        return {"definition": ("context", {"name": sym}),
                "callers": ("impact", {"target": sym, "direction": "upstream", "maxDepth": 1}),
                "impact": ("impact", {"target": sym, "direction": "upstream", "maxDepth": 2}),
                "search": ("query", {"search_query": sym})}
    if tool == "graphify":
        return {"definition": ("get_node", {"label": sym}),
                "callers": ("get_neighbors", {"label": sym, "relation_filter": "calls"}),
                "impact": ("affected", {"target": sym, "depth": 2}),
                "search": ("query_graph", {"question": sym})}
    if tool == "repowise":
        return {"definition": ("get_symbol", {"query": sym}),
                "callers": ("get_context", {"targets": [sym], "include": ["callers"]}),
                "impact": ("get_context", {"targets": [sym]}),
                "search": ("search_codebase", {"query": sym})}
    raise KeyError(tool)


def pct(xs, q):
    xs = sorted(xs)
    return xs[min(len(xs) - 1, int(round(q * (len(xs) - 1))))] if xs else None


def rg_baseline(copy, sym):
    """What an agent without a graph reads: a whole-word search for the name
    (git grep -n -w, the same lines rg -n -w prints for tracked files), then
    the first file that defines it."""
    out = subprocess.run(["git", "grep", "-n", "-w", sym], cwd=copy, capture_output=True).stdout
    definer = subprocess.run(["git", "grep", "-l", "-E", "-w",
                              r"(func|def|function|class|const)[[:space:]]+(\([^)]*\)[[:space:]]+)?" + sym],
                             cwd=copy, capture_output=True, text=True).stdout.split("\n")
    fb = 0
    if definer and definer[0]:
        fb = os.path.getsize(os.path.join(copy, definer[0]))
    return len(out), fb


def suite_query(tools, repos, rounds=3):
    for repo in repos:
        for tool in tools:
            base = "graphlume" if tool.startswith("graphlume") else tool
            copy = os.path.realpath("%s/work/cold/%s/%s" % (ROOT, base, repo))
            key = "%s|%s" % (tool, repo)
            if not os.path.isdir(copy):
                save("query", {key: {"status": "ERROR(no cold index; run the cold suite first)"}})
                continue
            env = env_for(base, copy)
            argv = mcp_argv(base, copy)
            if tool == "graphlume-standard":
                argv = [GL, "serve", "--profile", "standard"]
            out = {"status": "OK", "calls": [], "load_before": load_avg()}
            c = MCPClient(argv, copy, env, "%s/logs/query-%s-%s.err" % (ROOT, tool, repo))
            try:
                _, t_init = c.initialize(QUERY_CAP)
                out["init_ms"] = round(t_init * 1e3, 1)
                lat = {}
                for rnd in range(rounds):
                    for sym in SYMBOLS[repo]:
                        for kind, spec in calls_for(tool, copy, sym).items():
                            if spec is None:
                                if rnd == 0:
                                    out["calls"].append({"sym": sym, "kind": kind, "status": "N/A(no MCP tool)"})
                                continue
                            try:
                                resp, dt, raw = c.call(spec[0], spec[1], QUERY_CAP)
                            except MCPTimeout:
                                out["calls"].append({"sym": sym, "kind": kind, "status": "TIMEOUT"})
                                raise
                            if "first_query_ms" not in out:
                                out["first_query_ms"] = round(dt * 1e3, 2)
                            else:
                                lat.setdefault(kind, []).append(dt * 1e3)
                            if rnd == 0:
                                text = result_text(resp)
                                bad = "error" in resp or resp.get("result", {}).get("isError")
                                out["calls"].append({"sym": sym, "kind": kind, "tool": spec[0],
                                                     "status": "ERROR" if bad else "OK", "ms": round(dt * 1e3, 2),
                                                     "text_bytes": len(text.encode()), "wire_bytes": len(raw),
                                                     "head": text[:160]})
                allv = [x for v in lat.values() for x in v]
                out["warm"] = {"n": len(allv), "p50_ms": round(pct(allv, .5), 2), "p95_ms": round(pct(allv, .95), 2),
                               "p99_ms": round(pct(allv, .99), 2)}
                out["warm_by_kind_p50_ms"] = {k: round(pct(v, .5), 2) for k, v in lat.items()}
            except MCPTimeout:
                out["status"] = "TIMEOUT(>%ds per call)" % QUERY_CAP
            except Exception as e:  # server died or spoke something else
                out["status"] = "ERROR(%s: %s)" % (type(e).__name__, str(e)[:120])
            finally:
                c.close()
            ok = [x for x in out["calls"] if x.get("status") == "OK"]
            out["ok_calls"] = len(ok)
            out["total_text_bytes"] = sum(x["text_bytes"] for x in ok)
            out["total_wire_bytes"] = sum(x["wire_bytes"] for x in ok)
            save("query", {key: out})
            w = out.get("warm", {})
            print("query %-18s %-19s %-10s init=%sms first=%sms p50=%s p95=%s p99=%s ok=%d/%d text=%dB" % (
                tool, repo, out["status"][:10], out.get("init_ms"), out.get("first_query_ms"), w.get("p50_ms"),
                w.get("p95_ms"), w.get("p99_ms"), len(ok), len(out["calls"]), out["total_text_bytes"]), flush=True)
        base = {}
        ref = "%s/repos/%s" % (ROOT, repo)
        for sym in SYMBOLS[repo]:
            rgb, fb = rg_baseline(ref, sym)
            base[sym] = {"rg_bytes": rgb, "defining_file_bytes": fb}
        save("query", {"rg-baseline|%s" % repo: base})


def suite_schema():
    repo = "gitleaks"
    rows = {}
    servers = [("graphlume-" + p, "graphlume", [GL, "serve", "--profile", p])
               for p in ("compact", "minimal", "standard", "full")]
    servers += [(t, t, None) for t in TOOLS[1:]]
    for name, base, argv in servers:
        copy = os.path.realpath("%s/work/cold/%s/%s" % (ROOT, base, repo))
        if not os.path.isdir(copy):
            rows[name] = {"status": "ERROR(no cold index)"}
            continue
        c = MCPClient(argv or mcp_argv(base, copy), copy, env_for(base, copy))
        try:
            init, _ = c.initialize(QUERY_CAP)
            resp, _, raw = c.request("tools/list", timeout=QUERY_CAP)
            tools = resp["result"]["tools"]
            core = sum(len(json.dumps({k: t.get(k) for k in ("name", "description", "inputSchema")})) for t in tools)
            rows[name] = {"status": "OK", "tools": len(tools), "wire_bytes": len(raw),
                          "wire_tokens_est": len(raw) // 4, "name_desc_input_bytes": core,
                          "instructions_bytes": len(init.get("result", {}).get("instructions", "") or "")}
        except Exception as e:
            rows[name] = {"status": "ERROR(%s: %s)" % (type(e).__name__, str(e)[:100])}
        finally:
            c.close()
        print("schema %-20s %s" % (name, rows[name]), flush=True)
    save("schema", rows)


# ---- suite 4: call-edge dump -------------------------------------------------

def ro_rows(db, sql):
    """Reads a SQLite database through a private copy, so a WAL file the tool
    left behind is honoured and the tool's own files are never touched."""
    d = tempfile.mkdtemp(prefix="edges-")
    try:
        for suf in ("", "-wal", "-shm"):
            if os.path.exists(db + suf):
                shutil.copy(db + suf, d + "/x.db" + suf)
        con = sqlite3.connect(d + "/x.db")
        return con.execute(sql).fetchall()
    finally:
        shutil.rmtree(d, ignore_errors=True)


# The caller of code outside every function, as the TypeScript and Python
# oracles write it. A tool's file-level caller is written the same way.
MODULE = "<module>"


def bare(name):
    return re.split(r"[.:#/]", (name or "").replace("::", "."))[-1].strip("()* ")


def line_of(loc):
    m = re.search(r"\d+", str(loc or ""))
    return int(m.group()) if m else 0


def edges_of(tool, copy, env):
    """Yields (caller_file, caller_name, callee_file, callee_name, confidence)."""
    if tool == "graphlume":
        # The sixth column is set for a caller GraphLume made for a function
        # literal (a route's inline handler): the named function the literal
        # is written in, or <module>. score.py --literal-caller enclosing
        # scores such an edge under that name, as the go/types oracle names it.
        return ro_rows(copy + "/.graphlume/index.db", """
            SELECT sf.path, CASE WHEN s.kind = 'file' THEN '<module>' ELSE s.name END, df.path, d.name, e.confidence,
                   CASE WHEN s.name LIKE '(inline handler line %' THEN COALESCE((
                       SELECT p.name FROM symbols p
                        WHERE p.file_id = s.file_id AND p.id <> s.id AND p.kind IN ('function', 'method')
                          AND p.name NOT LIKE '(inline handler line %'
                          AND p.start_line <= s.start_line AND max(p.end_line, p.start_line) >= s.end_line
                        ORDER BY p.start_line DESC, p.end_line ASC LIMIT 1), '<module>') END
              FROM edges e JOIN edge_kinds k ON k.id = e.kind_id
              JOIN symbols s ON s.id = e.src_id JOIN files sf ON sf.id = s.file_id
              JOIN symbols d ON d.id = e.dst_id JOIN files df ON df.id = d.file_id
             WHERE lower(k.name) = 'calls'
               AND e.index_run_id = (SELECT max(id) FROM index_runs WHERE committed = 1)""")
    if tool == "cbm":
        db = glob.glob("%s/.cache/codebase-memory-mcp/%s.db" % (env["HOME"], cbm_project(copy)))
        return [(a, b, c, d, json.loads(p or "{}").get("confidence", "")) for a, b, c, d, p in ro_rows(db[0], """
            SELECT s.file_path, s.name, d.file_path, d.name, e.properties FROM edges e
              JOIN nodes s ON s.id = e.source_id JOIN nodes d ON d.id = e.target_id WHERE e.type = 'CALLS'""")]
    if tool == "codegraph":
        out = tempfile.mktemp(suffix=".json")
        subprocess.run(["codegraph", "export", "-p", copy, "-o", out], env=env, capture_output=True, timeout=120)
        g = json.load(open(out))
        os.remove(out)
        n = {x["id"]: x for x in g["nodes"]}
        return [(n[e["source"]].get("source_file"), n[e["source"]].get("name"), n[e["target"]].get("source_file"),
                 n[e["target"]].get("name"), (e.get("metadata") or {}).get("confidence", ""))
                for e in g["links"] if e.get("kind") == "calls" and e["source"] in n and e["target"] in n]
    if tool == "graphify":
        g = json.load(open(copy + "/graphify-out/graph.json"))
        n = {x["id"]: x for x in g["nodes"]}
        return [(n[e["source"]].get("source_file"), n[e["source"]].get("label"), n[e["target"]].get("source_file"),
                 n[e["target"]].get("label"), e.get("confidence", ""))
                for e in g["links"] if e.get("relation") == "calls" and e["source"] in n and e["target"] in n]
    if tool == "gitnexus":
        # Pages of 300: the CLI exits before a piped stdout past 64 KiB is flushed.
        rows, skip, page = [], 0, 300
        while True:
            q = ("MATCH (a)-[r:CodeRelation]->(b) WHERE r.type = 'CALLS' AND label(a) <> 'File' "
                 "RETURN a.filePath AS af, a.name AS an, b.filePath AS bf, b.name AS bn, r.confidence AS c "
                 "ORDER BY af, an, bf, bn SKIP %d LIMIT %d" % (skip, page))
            p = subprocess.run(["gitnexus", "cypher", "-l", str(page), q], cwd=copy, env=env, capture_output=True,
                               text=True, timeout=180)
            m = re.search(r"\{\s*\"markdown\".*?\"row_count\": \d+\s*\}", p.stdout + p.stderr, re.S)
            if not m:
                break
            md = json.loads(m.group())["markdown"].split("\n")[2:]
            got = [[c.strip() for c in l.strip("|").split("|")] for l in md if l.strip()]
            rows += [tuple(r[:5]) for r in got if len(r) >= 5]
            if len(got) < page:
                break
            skip += page
        return rows
    return None  # repowise: no symbol-level call edges are exported


def suite_edges(tools, repos):
    os.makedirs(ROOT + "/results/edges", exist_ok=True)
    for repo in repos:
        for tool in tools:
            base = tool.split("+")[0]
            copy = os.path.realpath("%s/work/cold/%s/%s" % (ROOT, tool.replace("+", "-"), repo))
            try:
                rows = edges_of(base, copy, env_for(base, copy))
            except Exception as e:
                print("edges %-18s %-12s ERROR %s: %s" % (tool, repo, type(e).__name__, str(e)[:120]), flush=True)
                continue
            if rows is None:
                print("edges %-18s %-12s N/A (no call-edge export)" % (tool, repo), flush=True)
                continue
            path = "%s/results/edges/%s-%s.tsv" % (ROOT, tool.replace("+", "-"), repo)
            with open(path, "w") as f:
                for row in rows:
                    a, b, c, d, conf = row[:5]
                    encl = row[5] if len(row) > 5 and row[5] else ""
                    f.write("%s\t%s\t%s\t%s\t%s%s\n" % ((a or "").lstrip("./"), b if b == MODULE else bare(b),
                                                     (c or "").lstrip("./"), bare(d), conf if conf is not None else "",
                                                     "\t" + (encl if encl == MODULE else bare(encl)) if encl else ""))
            print("edges %-18s %-12s %d call edges -> %s" % (tool, repo, len(rows), path), flush=True)


# ---- suite 4: the compilers' call edges ----------------------------------------

# Which compiler is asked about which repository: go/types (oracle/main.go),
# the TypeScript checker (oracle-ts/oracle.mjs), pyright (oracle-py/oracle.py).
ORACLE = {"gitleaks": "go", "prometheus": "go", "trpc": "ts", "fastapi": "py"}
HERE = os.path.dirname(os.path.abspath(__file__))
PNPM = T + "/pnpm/node_modules/pnpm/bin/pnpm.mjs"
# The checker binds a call on a value a dependency returns only when the
# dependency's types are installed. A repository's own install, with no
# scripts run, in a copy the tools under test never see.
ORACLE_DEPS = {"trpc": ["node", PNPM, "install", "--ignore-scripts", "--store-dir", T + "/pnpm-store",
                        "--filter", "./packages/*"]}
ORACLE_CAP = int(os.environ.get("BENCH_ORACLE_CAP", "3600"))


def oracle_cmd(lang, copy):
    if lang == "go":
        return [ROOT + "/bin/oracle", "-dir", copy]
    if lang == "ts":
        return ["node", "--max-old-space-size=8192", HERE + "/oracle-ts/oracle.mjs", "--dir", copy,
                "--ts", T + "/ts-oracle/node_modules/typescript"]
    return [ROOT + "/venvs/py-oracle/bin/python", HERE + "/oracle-py/oracle.py", "--dir", copy,
            "--langserver", T + "/py-oracle/node_modules/pyright/langserver.index.js",
            "--python", ROOT + "/venvs/py-oracle/bin/python"]


def suite_oracle(_tools, repos):
    """Writes results/edges/oracle-<repo>.tsv. The copy under work/oracle/ is
    kept between runs: it holds the dependencies ORACLE_DEPS installed."""
    os.makedirs(ROOT + "/results/edges", exist_ok=True)
    for repo in [r for r in repos if r in ORACLE]:
        lang = ORACLE[repo]
        copy = "%s/work/oracle/%s" % (ROOT, repo)
        if not os.path.isdir(copy):
            os.makedirs(os.path.dirname(copy), exist_ok=True)
            subprocess.run(["cp", "-R", "%s/repos/%s" % (ROOT, repo), copy], check=True)
        copy = os.path.realpath(copy)
        env = env_for("oracle", copy)
        env.update(GOMODCACHE=ROOT + "/gomod", GOPATH=ROOT + "/gopath", npm_config_cache=T + "/npmcache",
                   XDG_CACHE_HOME=ROOT + "/home/.cache", XDG_DATA_HOME=ROOT + "/home/.local/share",
                   XDG_STATE_HOME=ROOT + "/home/.local/state", COREPACK_HOME=T + "/corepack")
        log = "%s/logs/oracle-%s.log" % (ROOT, repo)
        if repo in ORACLE_DEPS and not os.path.isdir(copy + "/node_modules"):
            with open(log, "ab") as lf:
                if subprocess.run(ORACLE_DEPS[repo], cwd=copy, env=env, stdout=lf, stderr=lf).returncode != 0:
                    print("oracle %-12s dependencies not installed (see %s): calls on their values will be unbound"
                          % (repo, log), flush=True)
        path = "%s/results/edges/oracle-%s.tsv" % (ROOT, repo)
        t = time.perf_counter()
        with open(path + ".tmp", "wb") as out:
            try:
                p = subprocess.run(oracle_cmd(lang, copy), cwd=copy, env=env, stdout=out, stderr=subprocess.PIPE,
                                   timeout=ORACLE_CAP)
            except subprocess.TimeoutExpired:
                print("oracle %-12s TIMEOUT(>%ds)" % (repo, ORACLE_CAP), flush=True)
                continue
        with open(log, "ab") as lf:
            lf.write(p.stderr)
        summary = p.stderr.decode(errors="replace").strip().split("\n")[-1]
        if p.returncode != 0:
            print("oracle %-12s ERROR(exit %d) %s" % (repo, p.returncode, summary[:200]), flush=True)
            continue
        os.replace(path + ".tmp", path)
        print("oracle %-12s %s %.0fs -> %s\n  %s" % (repo, lang, time.perf_counter() - t, path, summary), flush=True)


# ---- suite 4b: cross-layer questions ------------------------------------------

def nl_call(tool, copy, question):
    """Each server's own free-text entry point."""
    if tool == "graphlume":
        return ("context", {"task": question})
    if tool == "cbm":
        return ("search_graph", {"project": cbm_project(copy), "query": question})
    if tool == "codegraph":
        return ("codegraph_explore", {"projectPath": copy, "query": question})
    if tool == "gitnexus":
        return ("query", {"search_query": question})
    if tool == "graphify":
        return ("query_graph", {"question": question})
    if tool == "repowise":
        return ("search_codebase", {"query": question})


def suite_crosslayer(tools, repos):
    """Three calls per question: the server's free-text tool with the
    question, its search tool and its definition tool with the query symbol.
    A question is a hit when any answer names one of the verified files."""
    truth = json.load(open(ROOT + "/results/crosslayer-truth.json"))
    for repo in [r for r in repos if r in truth]:
        for tool in tools:
            copy = os.path.realpath("%s/work/cold/%s/%s" % (ROOT, tool, repo))
            key = "%s|%s" % (tool, repo)
            out = {"status": "OK", "questions": [], "hits": 0, "total": len(truth[repo])}
            if not os.path.isdir(copy):
                save("crosslayer", {key: {"status": "ERROR(no cold index)"}})
                continue
            c = MCPClient(mcp_argv(tool, copy), copy, env_for(tool, copy),
                          "%s/logs/crosslayer-%s-%s.err" % (ROOT, tool, repo))
            try:
                c.initialize(QUERY_CAP)
                for q in truth[repo]:
                    std = calls_for(tool, copy, q["query_symbol"])
                    specs = [("free_text", nl_call(tool, copy, q["question"])), ("search", std["search"]),
                             ("definition", std["definition"])]
                    row = {"id": q["id"], "hit": False, "by_call": {}, "bytes": 0}
                    for label, spec in specs:
                        try:
                            resp, _, _ = c.call(spec[0], spec[1], QUERY_CAP)
                            text = result_text(resp)
                        except MCPTimeout:
                            row["by_call"][label] = "TIMEOUT"
                            raise
                        hit = any(p in text for p in q["must_include_any"])
                        row["by_call"][label] = hit
                        row["bytes"] += len(text.encode())
                        row["hit"] = row["hit"] or hit
                    out["questions"].append(row)
                    out["hits"] += row["hit"]
            except MCPTimeout:
                out["status"] = "TIMEOUT"
            except Exception as e:
                out["status"] = "ERROR(%s: %s)" % (type(e).__name__, str(e)[:120])
            finally:
                c.close()
            save("crosslayer", {key: out})
            print("crosslayer %-10s %-19s %-8s %d/%d  %s" % (tool, repo, out["status"], out["hits"], out["total"],
                  " ".join("%s%s" % (r["id"], "+" if r["hit"] else "-") for r in out["questions"])), flush=True)


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("suite", choices=["cold", "incr", "query", "schema", "edges", "oracle", "crosslayer"])
    ap.add_argument("--tools")
    ap.add_argument("--repos")
    a = ap.parse_args()
    os.makedirs(ROOT + "/logs", exist_ok=True)
    os.makedirs(ROOT + "/home", exist_ok=True)
    default_tools = {"cold": TOOLS, "incr": TOOLS,
                     "query": ["graphlume", "graphlume-standard"] + TOOLS[1:], "edges": TOOLS[:5]}
    tools = a.tools.split(",") if a.tools else default_tools.get(a.suite, TOOLS)
    repos = a.repos.split(",") if a.repos else (list(EXT) if a.suite == "incr" else REPOS)
    {"cold": suite_cold, "incr": suite_incr, "query": suite_query, "edges": suite_edges,
     "oracle": suite_oracle, "crosslayer": suite_crosslayer}.get(
        a.suite, lambda *_: suite_schema())(tools, repos)


if __name__ == "__main__":
    main()
