"""Minimal stdio MCP client used by the competitive benchmark.

Speaks newline-delimited JSON-RPC (the MCP stdio transport). Every read has a
deadline, so a server that hangs is reported as TIMEOUT instead of blocking the
run.
"""
import json
import os
import selectors
import signal
import subprocess
import time


class MCPTimeout(Exception):
    pass


class MCPClient:
    def __init__(self, argv, cwd, env=None, stderr_path=None):
        self.stderr = open(stderr_path, "wb") if stderr_path else subprocess.DEVNULL
        self.t_spawn = time.perf_counter()
        self.p = subprocess.Popen(argv, cwd=cwd, env=env, stdin=subprocess.PIPE,
                                  stdout=subprocess.PIPE, stderr=self.stderr,
                                  start_new_session=True)
        self.sel = selectors.DefaultSelector()
        self.sel.register(self.p.stdout, selectors.EVENT_READ)
        self.buf = b""
        self.next_id = 1

    def _readline(self, deadline):
        while b"\n" not in self.buf:
            left = deadline - time.perf_counter()
            if left <= 0:
                raise MCPTimeout()
            if not self.sel.select(left):
                raise MCPTimeout()
            chunk = os.read(self.p.stdout.fileno(), 1 << 16)
            if not chunk:
                raise EOFError("server closed stdout (exit %s)" % self.p.poll())
            self.buf += chunk
        line, self.buf = self.buf.split(b"\n", 1)
        return line

    def request(self, method, params=None, timeout=60.0):
        """Returns (response dict, seconds, raw response bytes)."""
        i = self.next_id
        self.next_id += 1
        msg = {"jsonrpc": "2.0", "id": i, "method": method}
        if params is not None:
            msg["params"] = params
        t = time.perf_counter()
        self.p.stdin.write(json.dumps(msg).encode() + b"\n")
        self.p.stdin.flush()
        deadline = t + timeout
        while True:
            line = self._readline(deadline).strip()
            if not line or not line.startswith(b"{"):
                continue  # log noise on stdout
            try:
                d = json.loads(line)
            except ValueError:
                continue
            if d.get("id") == i and ("result" in d or "error" in d):
                return d, time.perf_counter() - t, line
            if "method" in d and "id" in d:  # server->client request: refuse it
                self.p.stdin.write(json.dumps({"jsonrpc": "2.0", "id": d["id"], "error": {
                    "code": -32601, "message": "not supported by the benchmark client"}}).encode() + b"\n")
                self.p.stdin.flush()

    def initialize(self, timeout=60.0):
        d, dt, _ = self.request("initialize", {
            "protocolVersion": "2025-06-18", "capabilities": {},
            "clientInfo": {"name": "bench-competitive", "version": "1"}}, timeout)
        self.p.stdin.write(b'{"jsonrpc":"2.0","method":"notifications/initialized"}\n')
        self.p.stdin.flush()
        return d, time.perf_counter() - self.t_spawn

    def call(self, name, arguments, timeout=60.0):
        return self.request("tools/call", {"name": name, "arguments": arguments}, timeout)

    def close(self):
        try:
            self.p.stdin.close()
        except OSError:
            pass
        try:
            self.p.wait(timeout=5)
        except subprocess.TimeoutExpired:
            try:
                os.killpg(self.p.pid, signal.SIGKILL)
            except OSError:
                pass
            self.p.wait()
        if self.stderr is not subprocess.DEVNULL:
            self.stderr.close()


def result_text(resp):
    """The text an agent would be shown for a tools/call response."""
    if "error" in resp:
        return json.dumps(resp["error"])
    out = []
    for c in resp.get("result", {}).get("content", []):
        if c.get("type") == "text":
            out.append(c.get("text", ""))
    return "\n".join(out)
