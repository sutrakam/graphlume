(defpackage :shapes
  (:use :cl)
  (:export #:area))
(defpackage #:shapes.util (:use :cl))
(defpackage "SHAPES-TEST" (:use :cl))
(uiop:define-package shapes/all (:use :cl))

(in-package :shapes)

(defvar *count* 0)
(defparameter *scale* 1.5)
(defconstant +sides+ 4)
(deftype index () '(integer 0 *))

(defclass shape ()
  ((name :initarg :name :accessor shape-name)))
(cl:defclass square (shape)
  ((side :initarg :side)))
(DEFSTRUCT point x y)
(defstruct (circle (:constructor make-ring)) radius)
(define-condition bad-shape (error) ())

(defgeneric area (s))
(defmethod area ((s square))
  (* +sides+ (slot-value s 'side)))
(defun (setf area) (v s)
  (setf (slot-value s 'side) v))
(defun describe-shape (s)
  (defclass-like s)
  (area s))
(defmacro with-shape ((s) &body body)
  `(let ((,s nil)) ,@body))

; (defclass commented-out () ())
#| (defstruct also-commented) |#
(print "(defclass in-a-string () ())")
