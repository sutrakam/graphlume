# Audit log fields and their mapping to ECS and OCSF

Each tool call is one JSON line in `.graphlume/audit.jsonl`. The log records
sizes, names and salted hashes, never arguments or answers. This page lists the
fields and where a collector that speaks ECS (Elastic Common Schema) or OCSF
(Open Cybersecurity Schema Framework) should map them.

## Sending the log elsewhere

The file stays the record. Three optional outputs also send each line as it is
written, from the user config (`~/.config/graphlume/config.yml`; a repository's
`.graphlume.yml` cannot set them):

```yaml
audit:
  syslog: udp://logs.example.com:514      # or tcp://host:6514, or unix:///dev/log
  otlp_endpoint: http://collector.example.com:4318
  export_file: /var/log/graphlume/audit.jsonl
```

None is on by default, and each runs only while an audit log is kept
(`--audit-log` or `GRAPHLUME_AUDIT_LOG`). A network output (`udp://`, `tcp://`,
`otlp_endpoint`) is refused when `GRAPHLUME_OFFLINE` is set; a `unix://` socket
and the export file are local and allowed. Before a line reaches any output,
every string value in it is passed through the same redactor the index uses,
so a key that turned up in a client's user agent or a token name leaves as
`[REDACTED:<kind>]`; the audit log itself is not rewritten.

Exporting never fails or slows a tool call. Each output has a bounded queue
and its own sender; a line that does not fit, or that the collector or disk
does not take, is dropped and counted. The server logs one warning the first
time an output drops a line and the total when it exits; compare the log with
the collector if completeness matters. `graphlume doctor` reports the outputs
configured (`audit export`) and fails one a server would refuse to start with,
without sending anything.

**JSON-lines file.** `audit.export_file`, or `GRAPHLUME_AUDIT_EXPORT_FILE`
(which wins), names a file for a log shipper to collect; a relative path is
the project's. Each line is one JSON object: the audit line's fields under
their own names (the table below), keys sorted, plus `"schema":
"graphlume.audit/v1"`. A change that renames or retypes a field will carry a
new schema id. The file is created mode 0600, never written through a link, and
opened, appended to and closed for each batch of lines, never held open: after
logrotate (or anything else) renames it, the next line creates a new file at
the path, so no `copytruncate` or signal is needed. Several servers may append
to one file; each batch is one append-mode write. It may not be the audit log
itself.

**Syslog (RFC 5424).** One message per line: facility 13 (log audit); severity
6 for `ok`, 4 for `tool_error`, 3 for `protocol_error`. The header is
`<PRI>1 TIMESTAMP HOSTNAME graphlume PID tool_call`. The structured data
`[graphlume@32473 ...]` carries `tool`, `outcome`, `transport`, `token_name`,
`session`, `repo` and `duration_ms` when present; the message is the whole JSON
line. Over UDP each message is one datagram; over TCP each message is prefixed
with its length (RFC 6587 octet counting). `unix:///dev/log` (an absolute
socket path) sends to the local syslog daemon: one datagram per message, or,
when the socket is a stream one, framed as over TCP. Windows has no syslog
socket, so a `unix://` address is refused there with an error saying so.
Only the Go standard library is used; there is nothing to install.

**OTLP logs.** A POST of JSON to `<endpoint>/v1/logs`. Resource attribute
`service.name` is `graphlume`; each line is one log record whose body is the
line, whose time is the line's `time`, and whose severity is INFO, WARN or ERROR
from `outcome`. Every field is also an attribute named `graphlume.<field>`
(integers as `intValue`, booleans as `boolValue`).

## Compliance mode

`audit.compliance: true` in the user config makes two promises. The log keeps
rotated files at least 365 days: `audit.retention_days` below 365 is refused
when the config is read (0, which keeps them all, is accepted). And `serve
--http` (with `--all` too) and the portal hub fail closed: while the log cannot be written, every request except
`/healthz` is answered 503 with `Retry-After`, so no answer goes out without
its record.

## Field mapping

| Field | Meaning | ECS | OCSF |
|---|---|---|---|
| `time` | When the call finished, UTC | `@timestamp` | `time` |
| `transport` | `mcp`, `rest`, `cli`, `portal` | `network.protocol` | `metadata.product.feature.name` |
| `token_name` | Name of the token that made the call, never the token | `user.name` | `actor.user.name` |
| `session` | One agent's session on a server | `user.session.id` (`session.id`) | `actor.session.uid` |
| `client` | Calling client, `name@version` | `user_agent.original` | `http_request.user_agent` |
| `trace` | Trace id from `traceparent` | `trace.id` | `metadata.correlation_uid` |
| `tool` | Tool called, or `unknown_tool` | `event.action` | `api.operation` |
| `tool_hash` | Salted hash of an unknown tool name | `labels.tool_hash` | `unmapped.tool_hash` |
| `arg_shape`, `unknown_args`, `unknown_arg_hash`, `arg_bytes` | Argument names, types and sizes, no values | `labels.arg_shape` | `api.request.data` (shape only) |
| `arg_hash` | Salted hash of the tool and arguments | `event.hash` | `api.request.uid` |
| `duration_ms` | Time the call took | `event.duration` (nanoseconds: multiply by 1,000,000) | `duration` |
| `outcome` | `ok`, `tool_error`, `protocol_error`, or `no_index` (the call was made before the project had an index and was answered with what to run; exported as `ok` is) | `event.outcome` (`success` / `failure`), `event.reason` | `status`, `status_id` |
| `result_bytes`, `structured_bytes` | Size of the answer | `event.original` length; `labels.result_bytes` | `unmapped.result_bytes` |
| `cited_files`, `cited_file_bytes` | New files the answer named | `labels.cited_files` | `unmapped.cited_files` |
| `empty` | The answer had no rows | `labels.empty` | `unmapped.empty` |
| `prev`, `chain_v` | Hash chain link, see `graphlume audit verify` | `event.hash` (chain) | `unmapped.prev` |

For ECS use `event.category` `["database"]`, `event.kind`
`event` and `event.type` `["access"]`. For OCSF the class is API Activity
(`class_uid` 6003) with `activity_id` 99 (other) for a tool call.

`repo` is the id a repository is served under on `serve --all` (the `/r/<id>`
and `project` value), else the base name of its root. A call that names
another served repository with `project` is recorded twice: by the server it
arrived on, with its session, token and address and `routed_to` naming the
repository that answered, and by that repository, as an in-process call.

Fields not listed (for example `repo`, `routed_to`, `remote_addr`,
`user_agent` and `subject`, once a server records them) keep their own names under `labels.` in
ECS and `unmapped.` in OCSF until a mapping is agreed.
