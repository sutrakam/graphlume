-- 0036_run_capture: the node and edge families (index.capture) a run's rows
-- were extracted under. NULL, the default and every run written before this
-- column existed, is every family. Otherwise the kept families, sorted and
-- comma-separated: '' keeps none. An incremental pass whose setting differs
-- extracts every file again before it records the new value
-- (pipeline.reconcileCapture), and an answer that reads a left-out family
-- says so.
ALTER TABLE index_runs ADD COLUMN capture TEXT;
