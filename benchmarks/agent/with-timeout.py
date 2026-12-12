#!/usr/bin/env python3
"""with-timeout.py SECONDS CMD [ARGS...]: run CMD, and if it is still running after
SECONDS, kill its whole process group (TERM, then KILL after 5 s) and exit 124.
Otherwise exit with CMD's status. Needs only python3, so it works on macOS
without GNU coreutils. stdin, stdout and stderr are inherited."""
import os
import signal
import subprocess
import sys


def main(argv):
    limit = float(argv[0])
    p = subprocess.Popen(argv[1:], start_new_session=True)
    try:
        return p.wait(timeout=limit)
    except subprocess.TimeoutExpired:
        for sig, grace in ((signal.SIGTERM, 5), (signal.SIGKILL, None)):
            try:
                os.killpg(p.pid, sig)
            except ProcessLookupError:
                break
            try:
                p.wait(timeout=grace)
                break
            except subprocess.TimeoutExpired:
                continue
        return 124


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
