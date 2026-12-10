# Audit log fields and their mapping to ECS and OCSF

Each tool call is one JSON line in `.graphlume/audit.jsonl`. The log records
sizes, names and salted hashes, never arguments or answers. This page lists the
fields and where a collector that speaks ECS (Elastic Common Schema) or OCSF
(Open Cybersecurity Schema Framework) should map them.

## Sending the log elsewhere

The file stays the record. Two optional outputs also send each line as it is
written, from the user config (`~/.config/graphlume/config.yml`):

```yaml
audit:
  syslog: udp://logs.example.com:514      # or tcp://host:6514
  otlp_endpoint: http://collector.example.com:4318
```

Neither is on by default, and both are refused when `GRAPHLUME_OFFLINE` is set.
A line a collector does not take is dropped, never retried into a queue that
could slow a tool call; compare the file with the collector if completeness
matters.

**Syslog (RFC 5424).** One message per line: facility 13 (log audit); severity
6 for `ok`, 4 for `tool_error`, 3 for `protocol_error`. The header is
`<PRI>1 TIMESTAMP HOSTNAME graphlume PID tool_call`. The structured data
`[graphlume@32473 ...]` carries `tool`, `outcome`, `transport`, `token_name`,
`session`, `repo` and `duration_ms` when present; the message is the whole JSON
line. Over TCP each message is prefixed with its length (RFC 6587 octet
counting).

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
| `outcome` | `ok`, `tool_error`, `protocol_error` | `event.outcome` (`success` / `failure`), `event.reason` | `status`, `status_id` |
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
