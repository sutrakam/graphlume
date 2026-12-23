# Compatibility: binary version and schema version

The index database records its schema version (the highest applied migration
in `schema_migrations`). Each build embeds the migrations it knows, so the
version it expects is fixed.

| The index is | A build that knows... | Result |
|---|---|---|
| at the build's schema version | the same version | opens normally |
| older than the build | a newer version | read-only commands say `index schema is vN but this build expects vM`; `graphlume migrate` (or `graphlume index`) upgrades it in place |
| newer than the build | an older version | refused with `schema_newer`, for reads and writes alike; nothing is changed. Upgrade graphlume to the version that wrote the index |

| Release | Schema version it writes |
|---|---|
| v1.0.0 | v1 |
| v1.1.0 | v52 |

Check what a build expects with `graphlume migrate --check`.

## Going back

An older build never opens a newer index. To go back to an older release, step
the index back first, with the build that wrote it:

    graphlume migrate --down --to 40

Each migration is undone newest first, and the index records the version it is
now at. A migration ships a down step (`NNNN_name.down.sql` beside its up
step) only where the change can be undone without losing data. Migrations that
drop or rewrite data have none; `--down` then changes nothing and names the
migration that stops it. The way back from there is the `index.db.pre-vN` copy
`migrate` keeps before an upgrade, or `graphlume init` followed by
`graphlume index`.

Down steps ship for 0041 to 0052, so a v1.1.0 index steps back as far as v40.
That does not reach v1.0.0, which reads only v1: to return to it, restore the
`index.db.pre-v1` copy, or index again with that build.
