<!-- graphlume:guidance -->
## GraphLume

GraphLume serves a resolved index of this repository over MCP. For questions
about code that already exists, prefer it to grep and to opening files.

- Before changing code, call `context` with the task in plain English.
  It returns the files, symbols, tests and tables the change touches, found by
  following the call graph. One call instead of a dozen exploratory ones.
- Before editing a symbol, ask for its blast radius: `impact` where the
  profile exposes it, otherwise `callers`. Read it before the edit, not
  after a test fails.
- Before changing behaviour, `tests` says what to run and which signal
  found each test. A proven call edge outranks a matching filename.
- Every result carries a confidence. `exact` means a compiler proved it;
  `high`, `medium` and `low` were inferred and may be wrong. Treat anything
  below `exact` as a lead to verify, never as a fact to act on.
- An empty relationship result means UNRESOLVED, not absent. "No callers" is not
  proof a symbol is unused; do not delete or narrow one on that evidence.
- A `COVERAGE TOO LOW` or `COVERAGE UNKNOWN` note outranks the list beneath it.
  Run `graphlume resolve` and ask again rather than reporting that list.
- "No index has been built" is a missing index, not a broken tool. Run
  `graphlume index`, then `graphlume resolve`, and ask again.
- `symbol` matches whole names only; use `search` for partial ones.
  Generated, oversized and excluded files are not indexed, so absence from the
  index is not absence from the repository.
- The index is a snapshot, not your working tree. Read files you have just
  edited directly, or keep the index current with `graphlume watch`.
<!-- /graphlume:guidance -->
