# Worktrees, many agents and many repositories

This guide is for a machine where several checkouts, several coding agents and
several repositories run at once. Each part is optional; the defaults already
work for one checkout and one agent.

## Worktrees share one store

A repository's worktrees and its clones with the same origin share one store
under `~/.graphlume/stores/<key>/`. The store keeps one committed index for each
commit and settings combination, so a new worktree starts from the index of its
`HEAD`, or of the nearest ancestor that has one, instead of indexing from
nothing. Each checkout still has its own writable `.graphlume/index.db`, and
`.graphlume/store.json` names the store it uses.

The store is on by default. To turn it off for a user, set `storage.shared: false`
in the user config.

## Agents say what they are changing

Two agents in two worktrees can start on the same function without knowing it.
`graphlume lock acquire internal/pay/settle.go::Settle` (or the `lock` action of
`graphlume_edit`) tells the others. A lock is advice: an edit of that code in
another worktree is told about it, and nothing is refused. It expires after 30
minutes unless it is extended, so an agent that dies leaves nothing behind. See
[`lock`](../CLI.md#lock).

## One process for many repositories

`graphlume watch --all` runs one watcher for every repository that `init`
registered in `~/.graphlume/registry.json`, most recently used first:

```bash
graphlume watch --all
graphlume watch --all --max 5
```

`--max` sets how many repositories are watched at once. A repository with
`watch_policy: always` in the registry is watched even beyond that limit, and
`watch_policy: disabled` keeps one out. Updates from several repositories share
the machine's background slots, so a `git pull` across many repositories is
applied a few at a time.

A repository that fails to start is retried after 1 minute, then 5, then every
30, not on every rescan.

Run `watch --all` from a login item or a `systemd --user` unit rather than from a
shell you open and close.

## Writers: one per repository

`reindex.lock` stops several processes from writing the same index at once. A
command such as `index` or `resolve` that waits for it takes it in the order
the commands arrived, and background work steps aside for it. Both always
apply. Two settings tune how writers share the index:

- **Writer lease.** One `serve` per repository writes the index; the others read
  it. The lease is `.graphlume/writer.lease`. It is on by default
  (`freshness.writer_lease: true`).
- **Fair lock.** Writers that wait for `reindex.lock` take it in priority order
  instead of whoever polls first. It is on by default
  (`freshness.fair_lock: true`).

Leave both on. Set one to `false` only to rule it out when you suspect it, and
turn it back on afterwards.

A second `watch` on the same repository says it is already watched and leaves
it to the first one.

## Git hooks keep every checkout current

`graphlume hooks install` writes four managed hooks into the repository:
`post-commit`, `post-merge`, `post-checkout` and `post-rewrite`. The
`post-rewrite` hook runs once at the end of a rebase, so the index catches up
after `git rebase` and `git commit --amend` without a watcher running. While a
rebase is still in progress, the index waits and updates once it ends.

```bash
graphlume hooks install
graphlume hooks status
```

## Many agents: one shared server

Each editor or agent window that starts its own `serve` costs memory, and
thirty windows can use gigabytes. `serve --shared` runs one server per user on
`~/.graphlume/run/serve.sock`. Each client's stdio entry becomes a thin relay to
that server, which starts on demand the first time a client connects.

Point each agent's MCP entry at the shared relay. Each entry still names its
repository with `--project`:

```bash
claude mcp add graphlume -- graphlume --project /path/to/repo serve --shared
```

The shared server has one model, one writer per repository and one edit check
for all of its clients. Use the normal `serve` command for a single agent, or
when you need a per-client setting such as `--tool-profile` or `--allow-edits`.

## Checklist

1. `graphlume init` once in each repository, then `graphlume hooks install`.
2. Start `graphlume watch --all` from a login item, or rely on the git hooks alone.
3. Point each coding agent at `graphlume serve --shared`.
4. Check `graphlume doctor` when one repository looks stale.

For the individual flags, see the [CLI reference](../CLI.md). For the
configuration keys, see the [user guide](../USER_GUIDE.md#25-configuration-reference).
