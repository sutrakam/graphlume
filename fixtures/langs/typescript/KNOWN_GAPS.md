# TypeScript known gaps

## Recovered by a mask (internal/parse/mask_typescript.go)

A variable named `using` (`const using = ...; using.length`) is read as the start of
a resource-management declaration and costs the rest of the block. Each such
`using` is rewritten as `usinG`, the same length; `using x = ...`, comments and
strings are left alone.

## Known and not recovered

One real file (a product catalogue module) fails as a whole although each statement
in it parses on its own; the cause was not found. A file whose own source is broken
(an `import {` inside another import, an unescaped apostrophe in a string, a
corrupt byte in a comment) is reported partial and nothing can be recovered.

## Calls the resolver leaves unbound (measured 2026-12-16)

Definitions are extracted in both cases; it is the call that is not bound, so
callers and impact for these names are a lower bound.

- A call qualified by a namespace declared in source (`namespace Geo { export
  function area() {} }`, then `Geo.area()` or `mod.Geo.area()`). A member of a
  namespace is stored under its file, not under the namespace, so nothing ties
  `Geo.` to it. A bare call from inside the namespace is bound.
- A call through a local export alias (`export { Svc as Service }`, then
  `new Service().run()` in the importing file). The alias is not followed back
  to the class it renames.
