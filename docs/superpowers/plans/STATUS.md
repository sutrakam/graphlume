# Hardening plan status (audited 2026-12-03 against `dev` @ acb804f)

Derived from commit subjects since `974940f`, plus a check of which new packages have importers. A task is "done" only if a commit implements it; "unwired" means the package exists but nothing imports it.

| WS | Done | Pending |
|---|---|---|
| W0 | T1-T19 (all) | none |
| W1 | T1-T13 (all) | none |
| W2 | T3, T4, T6, T7, T8, T9, T10, T11 | T1 (modernc still v1.56.0), T2, T5, T12-T21 |
| W3 | T0, T1, T2, T5, T7-T10, T13-T21, T23 | T3, T4, T6, T11, T12, T22, T24, T25, T26 |
| W4 | T1-T5, T9, T13, T15, T16, T19, T21, T23, T26, T27, T28, T31, T32, T34 | T6, T7, T8, T10, T11, T12, T14, T17, T18, T20, T22, T24, T25, T29, T30, T33, T35, T36 |
| W5 | none | T1-T21 |
| W6 | none | T1-T25 |
| W7 | T4, T8 | T1-T3, T5-T7, T9-T24 |
| W8 | T2 | T1, T3-T21 |

Unwired packages (built, no importer): `sched`, `lease`, `governor`, `ticket`, `extractver`, `proofsource`. Their consumer tasks are W4 T11/T18/T20/T22/T24/T25, W7 T10-T12.

Notes
- W4 migration landed as `0009_resolve_queue.sql` (plan said 0008); numbering is next-free, as the master plan allows.
- Baseline at audit: `go build ./...` and `go vet ./...` pass.
