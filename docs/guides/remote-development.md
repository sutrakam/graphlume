# Remote development

When the code lives somewhere other than your laptop, GraphLume goes where the
code is. The index is built from the files on disk, so the binary, the index and
the MCP server all run on the machine that holds the repository. The agent
client may run elsewhere, and what it needs is a way to start the server there.

The rule for every setup below: **install inside the remote, index inside the
remote, and point the client's server entry at the remote's path**, never at a
path on your laptop.

## What changes in the server entry

The three facts in the [agent integration guide](../agent-integration.md#any-other-mcp-client)
stay the same. Only where they are evaluated moves.

| Fact | Local | Remote |
| --- | --- | --- |
| command | `graphlume` on your `PATH` | `graphlume` on the remote's `PATH`, or its absolute path there |
| `--project` | a path on your machine | the repository path as the remote sees it |
| index | `.graphlume/` in your checkout | `.graphlume/` in the remote checkout |

A server entry that names a laptop path fails on the remote with a missing
project, which is the intended behaviour: it never indexes the wrong tree.

## SSH

Install and index on the host:

```
ssh user@host
curl -fsSL https://raw.githubusercontent.com/sutrakam/graphlume/main/install.sh | sh
cd /path/to/repo && graphlume init
```

- **Agent runs on the host** (Claude Code in an SSH session): register it there
  with `claude mcp add graphlume -- graphlume --project /path/to/repo serve`.
  Nothing else is needed.
- **Agent runs on your laptop** and reaches the host over SSH: let the client
  start the server through `ssh`. The entry's command is `ssh` and its args end
  with the remote command:

```json
{
  "mcpServers": {
    "graphlume": {
      "command": "ssh",
      "args": ["user@host", "graphlume", "--project", "/path/to/repo", "serve"]
    }
  }
}
```

Use key-based login so the client is not left waiting on a password prompt, and
write the absolute path to `graphlume` if a non-interactive shell on the host
does not have it on `PATH`.

## Dev containers

Install GraphLume in the container image or in `postCreateCommand`, so each
rebuild has it:

```json
{
  "postCreateCommand": "curl -fsSL https://raw.githubusercontent.com/sutrakam/graphlume/main/install.sh | sh && graphlume init"
}
```

The workspace is mounted at `/workspaces/<name>`, so the entry uses that path.
For an editor attached to the container, a project-scope `.mcp.json` in the
repository root works unchanged because the path is the container's:

```json
{
  "mcpServers": {
    "graphlume": {
      "command": "graphlume",
      "args": ["--project", "/workspaces/<name>", "serve"]
    }
  }
}
```

If the index should survive rebuilds, keep `.graphlume/` in the mounted
workspace, which it is by default, rather than in the container's own layer.

## WSL

Treat WSL as a separate Linux machine. Install the Linux build inside the
distribution and keep the repository on the Linux filesystem (`~/src/...`)
rather than under `/mnt/c`, where file watching and git are slower.

- **Agent runs inside WSL**: register it with a Linux path, as for any local
  setup.
- **Agent runs on Windows** and the repository is in WSL: start the server
  through `wsl.exe`:

```json
{
  "mcpServers": {
    "graphlume": {
      "command": "wsl.exe",
      "args": ["graphlume", "--project", "/home/me/src/repo", "serve"]
    }
  }
}
```

Do not mix the Windows binary with a WSL path, or the Linux binary with a
`C:\` path. The `--project` path must be valid for the binary that reads it.

## Codespaces

A codespace is a dev container, so the dev container steps apply. Add the
install line to `postCreateCommand` in `.devcontainer/devcontainer.json`, and
the repository path is `/workspaces/<repository name>`. For a client running in
the codespace's editor, register the server there with that path.

A client outside the codespace cannot reach `127.0.0.1` inside it. Either run
the client in the codespace, or forward the port and use the
[HTTP transport](coding-agents.md#remote-mcp-over-http) with a token. Keep the
forwarded port private, since the token is the only gate.

## Checking it

From inside the remote, `graphlume doctor` reports the binary, the index and
the hooks as that machine sees them. If the client cannot start the server,
run the exact command from its entry in a terminal on the remote first.
