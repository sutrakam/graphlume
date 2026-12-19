-- Undo 0051: the route guard rows are dropped. They are derived from source
-- by the resolve pass, so a later upgrade and resolve writes them again.
DROP TABLE IF EXISTS route_guards;
