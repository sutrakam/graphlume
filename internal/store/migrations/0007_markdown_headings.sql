-- 0007_markdown_headings: Markdown section titles get their own kind.
--
-- internal/parse stored every Markdown heading as kind 'package', so
-- definition counts (status, the portal's Home, overview) counted section
-- titles: 175 of 673 on one repository, 29,864 on another. From this version
-- the parser writes 'heading'; this relabels what earlier versions stored, so
-- an upgraded index answers as a fresh one would. A 'package' in any other
-- language is a real package and is left alone.
--
-- From this version internal/parse also fills symbols.signature for
-- functions, methods, classes, interfaces and type aliases (the comment on the
-- column in 0001 predates that; shipped migrations are not edited). Rows of
-- earlier versions keep an empty signature until their file is re-indexed.
UPDATE symbols SET kind = 'heading'
 WHERE kind = 'package'
   AND file_id IN (SELECT id FROM files WHERE language = 'markdown');

-- Changing a kind fires no run_stats trigger (they watch inserts and
-- deletes), so the cached figures are marked stale here.
UPDATE run_stats SET valid = 0;
