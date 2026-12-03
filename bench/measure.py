#!/usr/bin/env python3
"""measure.py REPO STEP -- CMD [ARGS...]: run CMD, print one JSON line.

{"repo": REPO, "step": STEP, "exit": N, "wall_s": S, "max_rss_mb": M}

Wall time is monotonic; peak memory is the child's ru_maxrss, which Linux
reports in KiB and macOS in bytes. Portable where /usr/bin/time is not: BSD
time has -l, GNU time has -v, and the container has only one of them.
"""
import json
import resource
import subprocess
import sys
import time


def measure(repo, step, cmd):
    start = time.monotonic()
    code = subprocess.call(cmd, stdout=subprocess.DEVNULL)
    wall = time.monotonic() - start
    rss = resource.getrusage(resource.RUSAGE_CHILDREN).ru_maxrss
    mb = rss / (1024 * 1024) if sys.platform == "darwin" else rss / 1024
    return {"repo": repo, "step": step, "exit": code, "wall_s": round(wall, 3), "max_rss_mb": round(mb, 1)}


def main(argv):
    if len(argv) < 4 or argv[2] != "--":
        sys.stderr.write(__doc__)
        return 2
    row = measure(argv[0], argv[1], argv[3:])
    print(json.dumps(row, sort_keys=True))
    return row["exit"]


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
