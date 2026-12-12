#!/usr/bin/env python3
"""Score one run: score.py TASK.json WORKDIR SUMMARY.json ARM REPEAT > row.json

success:
  read task  - the final answer contains every truth.expect_all string and
               none of truth.expect_none;
  edit task  - `check` exits 0 in WORKDIR, and no write truncated a file.
errored: the run left no result event (crash, kill, empty transcript). It keeps
  success 0 (intention to treat); analyze.py drops it from cost, token and time.
exit_code: claude's exit status, when run.sh passes it. 124 means run.sh's
  timeout killed the run: errored, success 0, whatever the partial transcript says.
truncating_writes: files the run changed (git diff against the task's sha)
  that lost more than half their original lines, unless the task lists them
  in allowed_rewrites.
"""
import json
import subprocess
import sys

TIMEOUT_EXIT = 124  # with-timeout.py's status for a run it killed


def truncating(workdir, sha, allowed):
    out = subprocess.run(["git", "-C", workdir, "diff", "--numstat", sha], capture_output=True, text=True).stdout
    n = 0
    for line in out.splitlines():
        parts = line.split("\t")
        if len(parts) != 3 or parts[0] == "-" or parts[2] in allowed:
            continue
        deleted = int(parts[1])
        orig = subprocess.run(["git", "-C", workdir, "show", f"{sha}:{parts[2]}"], capture_output=True, text=True)
        if orig.returncode != 0:
            continue  # a new file cannot be truncated
        lines = orig.stdout.count("\n")
        if lines and deleted > lines / 2:
            n += 1
    return n


def main(task_path, workdir, summary_path, arm, repeat, exit_code=None):
    task = json.load(open(task_path, encoding="utf-8"))
    s = json.load(open(summary_path, encoding="utf-8"))
    trunc = truncating(workdir, task["sha"], set(task.get("allowed_rewrites", [])))
    if task["kind"] == "read":
        ans = s.get("result", "")
        ok = all(x in ans for x in task["truth"].get("expect_all", [])) and not any(
            x in ans for x in task["truth"].get("expect_none", []))
    else:
        ok = subprocess.run(["bash", "-c", task["check"]], cwd=workdir).returncode == 0 and trunc == 0
    contamination = 0
    try:
        contamination = sum(1 for _ in open(f"{workdir}/.bench-contamination", encoding="utf-8"))
    except OSError:
        pass
    timed_out = exit_code is not None and int(exit_code) == TIMEOUT_EXIT
    row = {"task": task["id"], "category": task["category"], "kind": task["kind"], "arm": arm, "repeat": int(repeat),
           "success": int(ok and not s.get("is_error", True) and not s.get("errored", False) and not timed_out),
           "errored": int(bool(s.get("errored", False)) or exit_code is not None and int(exit_code) == TIMEOUT_EXIT), "exit_code": None if exit_code is None else int(exit_code),
           "truncating_writes": trunc,
           "contamination": contamination, **{k: v for k, v in s.items() if k != "result"}}
    json.dump(row, sys.stdout)
    sys.stdout.write("\n")


if __name__ == "__main__":
    main(*sys.argv[1:7])
