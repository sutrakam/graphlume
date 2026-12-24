; Method declarations
(method_declaration
  name: (identifier) @func.name) @func.def

; Constructors, which the index stores as methods. Read only to tell which
; functions changed.
(constructor_declaration
  name: (identifier) @change.name) @change.def

; Calls (Assert.*, assertEquals, etc.)
(method_invocation
  name: (identifier) @call.fn) @call.expr

; Annotations (@Disabled, @Ignore, @Test)
(marker_annotation
  name: (identifier) @ann.name) @ann.node
(annotation
  name: (identifier) @ann.name) @ann.node

; Empty catch_clause
(catch_clause
  body: (block) @catch.body) @catch.stmt

; Comments
(line_comment) @comment
(block_comment) @comment

; Imports
(import_declaration) @import.stmt
