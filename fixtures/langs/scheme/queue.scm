; (define commented 1)
#| (define also-commented 1) |#
(define-library (data queue)
  (export make-queue)
  (begin
    (define in-library 1)))

(define-record-type <queue>
  (make-queue head tail)
  queue?
  (head queue-head set-queue-head!)
  (tail queue-tail))
(define-record-type point
  (fields x y)
  (protocol (lambda (new) new)))
(define-record-type cell #t cell?)
(define-structure pair-of a b)

(define-syntax while
  (syntax-rules () ((_ c b ...) (let loop () (when c b ... (loop))))))
(define-syntax-rule (unless* c b) (if c #f b))

(define limit 10)
(define-values (low high) (values 1 9))
(define square (lambda (x) (* x x)))
(define pick (case-lambda ((a) a) ((a b) b)))
(define (enqueue! q x)
  (define local 1)
  (define (helper y) y)
  (helper x))
(define ((adder n) x) (+ n x))
(let ((z 1))
  (define inner 2)
  z)
#;(define (skipped x) x)
(display "(define (in-a-string) 1)")
(define last 1)
