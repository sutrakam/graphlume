# GraphLume

Compiler-proven code intelligence for AI coding agents: callers, blast radius and tests over MCP, each with file:line evidence and a confidence level. Local, one Go binary.

```bash
npm install -g @sutrakam/graphlume
cd your-project
graphlume init --all
```

Or run it without installing, for example as an MCP server:

```bash
npx -y @sutrakam/graphlume --project /path/to/repo serve
```

This package holds no binary and runs no install script. npm installs the
one platform package that matches the machine (`@sutrakam/graphlume-darwin-arm64`,
`-darwin-x64`, `-linux-arm64`, `-linux-x64`, `-win32-x64` or `-win32-arm64`), each holding the
release binary byte for byte, and the `graphlume` command runs it. An install
with optional dependencies turned off skips that package; the command then
says so.

Documentation, other installers and release verification:
https://github.com/sutrakam/graphlume
