-- 0047_parse_clock_stops: a file the wall clock keeps stopping is not parsed
-- on every refresh.
--
-- A parse the wall-clock allowance stopped is run-dependent (the machine was
-- busy, or the file is too slow for any machine), so a refresh reads such a
-- file again even when its bytes are unchanged. A file that is truly too slow
-- then costs its whole allowance (4 s for a small file, up to the 60 s
-- ceiling) on every refresh.
--
-- One row per file whose last parse the clock stopped: the content it stopped
-- on (content_hash, as files.content_hash), the allowance it ran under in
-- microseconds (limit_us), and how many parses in a row the clock stopped on
-- that content under that allowance or a smaller one (stops). Once stops
-- reaches three a refresh leaves the file as the index holds it and reports it
-- as "skipped: parse too slow", until its content changes, the allowance for
-- it is raised above limit_us, or a full index reads every file again. A parse
-- that is not stopped by the clock deletes the row.
--
-- Keyed by path and not by run: the count is about bytes and an allowance,
-- which a new run does not change. No index: the primary key is the only
-- lookup.
CREATE TABLE parse_clock_stops (
    path         TEXT    NOT NULL PRIMARY KEY,
    content_hash TEXT    NOT NULL,
    limit_us     INTEGER NOT NULL,
    stops        INTEGER NOT NULL DEFAULT 1
);
