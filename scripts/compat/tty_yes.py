#!/usr/bin/env python3
"""Runs one command in a pseudo-terminal and answers every yes/no question
with "y", as a person who accepts every offer would. A password prompt (an
installer asking for an administrator password) gets no password: the
driver ends the input (Ctrl-D), so the install fails as it would for a
person who has none, and the run goes on instead of waiting forever.

    python3 -I scripts/compat/tty_yes.py <raw-dir> -- <command> [args...]

Writes into <raw-dir>:
  init.out     everything the command printed (stdout and stderr share the
               terminal), escape sequences removed
  init.err     the lines of it that are warnings or errors (level=WARN or
               level=ERROR), which report.py reads from there
  answers.txt  each question answered, one per line; a password prompt
               as "<prompt> (no password given)"
  time.txt     the command's peak resident memory, in the line format of
               macOS /usr/bin/time -l, which report.py reads
Exits with the command's exit code.

The command runs with NO_COLOR=1, so prompts are plain text, and with
GRAPHLUME_ENRICH=foreground: at a terminal resolve otherwise leaves the
compiler indexers to a background process, and the record would be taken
before they finish.
"""
import os
import pty
import re
import select
import sys

QUESTION = re.compile(r"\[(Y/n|y/N)\]")
PASSWORD = re.compile(r"[Pp]assword[^\n]*:\s*$")
ESCAPE = re.compile(r"\x1b\[[0-9;?]*[A-Za-z]")
WARN = re.compile(r"level=(ERROR|WARN)")


def main(argv):
    if len(argv) < 4 or argv[2] != "--":
        sys.stderr.write(__doc__)
        return 2
    raw, cmd = argv[1], argv[3:]
    env = dict(os.environ, NO_COLOR="1", GRAPHLUME_ENRICH="foreground")
    pid, fd = pty.fork()
    if pid == 0:
        try:
            os.execvpe(cmd[0], cmd, env)
        except OSError as e:
            sys.stderr.write("tty_yes: cannot run %s: %s\n" % (cmd[0], e))
        os._exit(127)

    lines, answers, buf = [], [], ""
    status = usage = None

    def take(chunk):
        nonlocal buf
        buf += chunk
        parts = re.split(r"\r\n|\n|\r", buf)
        buf = parts.pop()
        lines.extend(ESCAPE.sub("", p) for p in parts)
        pending = ESCAPE.sub("", buf)
        if QUESTION.search(pending):
            answers.append(pending.strip())
            lines.append(pending)
            buf = ""
            os.write(fd, b"y\r")
        elif PASSWORD.search(pending):
            answers.append(pending.strip() + " (no password given)")
            lines.append(pending)
            buf = ""
            os.write(fd, b"\x04")

    def read_some():
        try:
            return os.read(fd, 4096).decode("utf-8", "replace")
        except OSError:  # EIO: the command closed the terminal
            return ""

    while True:
        ready, _, _ = select.select([fd], [], [], 0.5)
        if ready:
            chunk = read_some()
            if not chunk:
                break
            take(chunk)
            continue
        done, st, ru = os.wait4(pid, os.WNOHANG)
        if done:
            status, usage = st, ru
            while select.select([fd], [], [], 0)[0]:
                chunk = read_some()
                if not chunk:
                    break
                take(chunk)
            break
    if buf:
        lines.append(ESCAPE.sub("", buf))
    if status is None:
        _, status, usage = os.wait4(pid, 0)
    os.close(fd)

    rss = usage.ru_maxrss if sys.platform == "darwin" else usage.ru_maxrss * 1024
    with open(os.path.join(raw, "init.out"), "w", encoding="utf-8") as f:
        f.write("\n".join(lines) + "\n")
    with open(os.path.join(raw, "init.err"), "w", encoding="utf-8") as f:
        f.write("".join(l + "\n" for l in lines if WARN.search(l)))
    with open(os.path.join(raw, "answers.txt"), "w", encoding="utf-8") as f:
        f.write("".join(a + "\n" for a in answers))
    with open(os.path.join(raw, "time.txt"), "w", encoding="utf-8") as f:
        f.write("%d  maximum resident set size\n" % rss)
    return os.waitstatus_to_exitcode(status)


if __name__ == "__main__":
    sys.exit(main(sys.argv))
