; Function declarations & method definitions
(function_declaration
  name: (identifier) @func.name) @func.def

(method_definition
  name: (property_identifier) @func.name) @func.def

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
