; Function declarations & method definitions
(function_declaration
  name: (identifier) @func.name) @func.def

(method_definition
  name: (property_identifier) @func.name) @func.def

; The other forms the index stores as a function: a generator, a name bound to
; an arrow function or function expression. Read only to tell which functions
; changed.
(generator_function_declaration
  name: (identifier) @change.name) @change.def

(variable_declarator
  name: (identifier) @change.name
  value: [(arrow_function) (function_expression) (generator_function)]) @change.def

; Calls (expect, assert, it.skip, test.skip, describe.skip)
(call_expression
  function: (_) @call.fn) @call.expr

; Empty catch_clause
(catch_clause
  body: (statement_block) @catch.body) @catch.stmt

; Comments (@ts-ignore, @ts-nocheck, @ts-expect-error)
(comment) @comment

; Imports
(import_statement
  source: (string) @import.path)
