# Query language

The index is a SQLite file, and its query language is SQL. Two surfaces expose it, both read-only:

- `graphlume query "<sql>"` for a person at a terminal.
- The `graph` tool, for an agent, over the same tables with a `limit` argument and tighter bounds.

Use them for a question no other command answers. The tables are the index's own storage and change between versions, so a script that must keep working should call [`graphlume tool call`](mcp-tools.md) instead.

## Rules

| Rule | Detail |
|---|---|
| One statement | A single `SELECT` or `WITH`; a second statement after `;` is refused on both surfaces |
| Writes refused | `graphlume query` accepts only a statement whose first word is `SELECT` or `WITH`, so `INSERT`, `UPDATE`, `DELETE`, `DROP`, `ATTACH`, `PRAGMA` and `VACUUM` are refused for that reason. The `graph` tool scans the whole query and refuses a list of write and admin keywords (those plus `ALTER`, `CREATE`, `REPLACE`, `BEGIN`, `COMMIT` and others), `pragma_*` functions, `load_extension`, `randomblob`, `zeroblob` and the raw-page tables, and any bind parameter |
| Read-only | Both open the index read-only (the tool on a `query_only` connection), so a write hidden inside a `WITH` fails too |
| Rows | `graphlume query`: at most `--limit` rows, default 50, never above 5000. `graph`: at most `limit` rows, default 50, never above 200 |
| Time | `graphlume query`: a query that runs longer than 15 seconds is cancelled. `graph`: the limit is 3 seconds |
| `:run` | In `graphlume query`, `:run` is the id of the committed index run. The `graph` tool takes no bind parameters |

Every table holds rows for every run, so filter on `index_run_id = :run` in `graphlume query`, or a symbol counts twice after a re-index.

List the tables and columns:

```
graphlume query --schema
```

## Tables

| Table | One row per | Key columns |
|---|---|---|
| `files` | indexed file | `id`, `index_run_id`, `path`, `language`, `size_bytes`, `parse_status` |
| `symbols` | definition | `id`, `index_run_id`, `file_id`, `kind`, `name`, `fqn`, `start_line`, `end_line`, `signature`, `doc`, `exported`, `confidence` |
| `edges` | relationship between two symbols, stored compactly | `id`, `index_run_id`, `src_id`, `dst_id`, `kind_id`, `confidence`, `source_id`, `evidence_file_id`, `evidence_line` |
| `edges_v` | the same edge, with its names resolved | `src_id`, `dst_id`, `kind` (`CALLS`, ...), `confidence`, `source`, `evidence_file`, `evidence_line` |
| `file_edges` | `(src_file_id, dst_file_id, kind, confidence)` | `n`, the number of edges summed |
| `file_symbols` | file | `file_id`, `n`, the number of definitions |
| `symbol_references` | identifier use, resolved or not | `id`, `index_run_id`, `file_id`, `name`, `kind`, `receiver`, `start_line`, `resolved_symbol_id`, `resolution` |
| `table_accesses` | database table a symbol reads or writes | `id`, `index_run_id`, `file_id`, `table_name`, `access`, `verb`, `src_symbol_id`, `start_line` |
| `client_calls` | outgoing HTTP call | `id`, `index_run_id`, `file_id`, `method`, `path`, `client`, `src_symbol_id`, `start_line` |

The `graph` tool's argument text names `references`, `http_routes` and `data_access`. None of the three is a table: `references` is not even a valid bare name in SQL, and the other two are refused as unknown. Use `symbol_references`, `table_accesses` and `client_calls` above.

`edges` holds the kind, source and evidence file as ids; read `edges_v` to filter or group on them by name. `src_id` and `dst_id` join to `symbols.id`; `symbols.file_id` joins to `files.id`.

Confidence is one of `exact`, `high`, `medium`, `low`. Act on `exact` and `high`, verify `medium`, and treat `low` as a hint.

## Examples

Definitions by kind:

```sql
SELECT kind, COUNT(*) AS n
FROM symbols
WHERE index_run_id = :run
GROUP BY kind
ORDER BY n DESC
```

The most called symbols:

```sql
SELECT s.name, COUNT(*) AS callers
FROM edges_v e
JOIN symbols s ON s.id = e.dst_id
WHERE e.index_run_id = :run AND e.kind = 'CALLS'
GROUP BY s.id
ORDER BY callers DESC, s.name
LIMIT 20
```

Where a symbol is defined:

```sql
SELECT s.name, s.kind, f.path, s.start_line
FROM symbols s
JOIN files f ON f.id = s.file_id
WHERE s.index_run_id = :run AND s.name = 'Settle'
```

Edges by how sure the index is:

```sql
SELECT confidence, COUNT(*) AS n
FROM edges
WHERE index_run_id = :run
GROUP BY confidence
ORDER BY n DESC
```

Files with the most definitions:

```sql
SELECT f.path, fs.n
FROM file_symbols fs
JOIN files f ON f.id = fs.file_id
WHERE fs.index_run_id = :run
ORDER BY fs.n DESC, f.path
LIMIT 10
```

Which files depend on which, strongest first:

```sql
SELECT a.path AS src, b.path AS dst, fe.kind, fe.n
FROM file_edges fe
JOIN files a ON a.id = fe.src_file_id
JOIN files b ON b.id = fe.dst_file_id
WHERE fe.index_run_id = :run
ORDER BY fe.n DESC, a.path, b.path
LIMIT 20
```

Files that failed to parse (none, in a healthy index):

```sql empty
SELECT path, parse_status, parse_error
FROM files
WHERE index_run_id = :run AND parse_status <> 'ok'
```

## From an agent

The `graph` tool takes the same tables but no bind parameters, so write the run filter as a literal or leave it out. Its rows come back under SOURCE EVIDENCE, because text columns such as `doc` and `signature` hold what the repository wrote.

Definitions by kind, over every run:

```sql graph
SELECT kind, COUNT(*) AS n
FROM symbols
GROUP BY kind
ORDER BY n DESC
```

Where a symbol is defined:

```sql graph
SELECT s.name, s.kind, f.path, s.start_line
FROM symbols s
JOIN files f ON f.id = s.file_id
WHERE s.name = 'Settle'
```

Identifier uses by how they resolved:

```sql graph
SELECT name, kind, resolution, COUNT(*) AS n
FROM symbol_references
GROUP BY name, kind, resolution
ORDER BY n DESC
LIMIT 20
```
