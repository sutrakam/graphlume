; Function definitions
(function_definition
  name: (identifier) @func.name) @func.def

; Calls (assertions, pytest.skip)
(call
  function: (_) @call.fn) @call.expr

; Decorators (@pytest.mark.skip)
(decorator) @skip.decorator

; `except ...: pass` or empty except
(except_clause
  (block) @except.body) @except.stmt

; Comments (# type: ignore, # noqa)
(comment) @comment

; Imports
(import_statement
  name: (_) @import.path)
(import_from_statement
  module_name: (_) @import.path)
