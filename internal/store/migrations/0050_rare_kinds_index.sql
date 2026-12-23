-- 0050_rare_kinds_index: a run's endpoints, events, tables and packages are
-- found from an index instead of from every symbol row.
--
-- About a dozen passes at the end of every resolve read one of these kinds
-- (route mounting for Python, Express and Go, handler binding, client calls,
-- infrastructure, table access, events, R packages). With no index on kind,
-- each read scanned every symbol of the run. On Humanizer, whose 118,000
-- symbols are mostly YAML keys and Markdown headings, each scan cost about a
-- third of a second of a cold index, for kinds the repository does not have.
--
-- Partial on the four kinds, as 0049 is on two: it holds only those rows,
-- costs nothing when any other symbol is written, and is used only by a
-- statement that states the same list (`kind IN ('endpoint', 'event',
-- 'table', 'package')`); no other read of symbols changes plan.
CREATE INDEX idx_symbols_rare_kinds ON symbols (index_run_id, kind)
    WHERE kind IN ('endpoint', 'event', 'table', 'package');
