; Function and method declarations for symbol alignment
(function_declaration
  name: (identifier) @func.name) @func.def

(method_declaration
  name: (field_identifier) @func.name) @func.def

; Calls (filtered in Go for assertions, skips, and error-swallowing)
(call_expression
  function: (_) @call.fn) @call.expr

; Assignments of the form `_ = fn(...)`
(assignment_statement
  left: (expression_list (identifier) @assign.lhs)
  right: (expression_list (call_expression) @assign.call))

; `if err != nil { return nil }` or empty `if err != nil {}`
(if_statement
  condition: (binary_expression) @if.cond
  consequence: (block) @if.body) @if.stmt

; Comments (checked for //nolint)
(comment) @comment

; Imports (for boundary policy checks)
(import_spec
  path: (interpreted_string_literal) @import.path)
