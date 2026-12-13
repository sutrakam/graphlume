-- Adjudicated call sites that produced no resolver edge, by language, receiver
-- kind and the resolver's own outcome. Read-only; run against a database that
-- holds a heuristic resolve and an imported compiler index:
--
--   sqlite3 -readonly -header -csv .graphlume/index.db < scripts/accuracy/misses_by_shape.sql
--
-- Mirrors accuracyCTE in internal/registry/accuracy.go: a call site is a line the
-- compiler resolved to exactly one target whose name a parsed call on that line
-- carries. Withdrawn resolver edges are not counted as answers here, so the total
-- can exceed `graphlume accuracy`'s missed_call_sites by the withdrawn ones.
WITH run AS (
    SELECT id FROM index_runs WHERE committed = 1 ORDER BY id DESC LIMIT 1),
unambiguous AS (
    SELECT e.evidence_file_id AS fid, e.evidence_line AS l, MIN(e.dst_id) AS dst
      FROM edges e, run
     WHERE e.index_run_id = run.id AND e.source_id = 1 AND e.evidence_file_id IS NOT NULL
     GROUP BY e.evidence_file_id, e.evidence_line
    HAVING COUNT(DISTINCT e.dst_id) = 1),
truth AS (
    SELECT f.id AS fid, u.l AS l, COALESCE(NULLIF(f.language, ''), 'unknown') AS lang, ts.name AS name
      FROM unambiguous u
      JOIN files f ON f.id = u.fid
      JOIN symbols ts ON ts.id = u.dst),
answered AS (
    SELECT DISTINCT e.evidence_file_id AS fid, e.evidence_line AS l, s.name AS name
      FROM edges e
      JOIN run ON e.index_run_id = run.id
      JOIN symbols s ON s.id = e.dst_id
     WHERE e.kind_id IN (SELECT id FROM edge_kinds WHERE name IN ('CALLS', 'INSTANTIATES'))
       AND (CASE WHEN e.prior_source <> '' THEN e.prior_source
                 ELSE (SELECT name FROM edge_sources WHERE id = e.source_id) END) = 'source_code')
SELECT t.lang AS language,
       r.receiver_kind AS receiver_kind,
       (CASE WHEN r.prior_resolution <> '' THEN r.prior_resolution ELSE r.resolution END) AS resolver_outcome,
       COUNT(DISTINCT t.fid || ':' || t.l) AS call_sites
  FROM truth t
  JOIN symbol_references r
    ON r.file_id = t.fid AND r.start_line = t.l AND r.kind LIKE '%call%' AND r.name = t.name
 WHERE NOT EXISTS (SELECT 1 FROM answered a WHERE a.fid = t.fid AND a.l = t.l AND a.name = t.name)
 GROUP BY 1, 2, 3
 ORDER BY 1, 4 DESC;
