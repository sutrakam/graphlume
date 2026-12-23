-- Undo 0047: the clock-stop counts are dropped. Nothing a re-index cannot
-- rebuild: without them a too-slow file is parsed again by every refresh, as
-- before, and three refreshes count it again.
DROP TABLE IF EXISTS parse_clock_stops;
