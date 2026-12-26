# Scheme: known gaps

An R6RS `(define-record-type point (fields x y))` defines `make-point`, `point?`,
`point-x` and `point-y` without writing them. Only the names a file writes are
recorded, so there only `point` is.
