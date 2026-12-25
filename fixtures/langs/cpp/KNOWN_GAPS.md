# C++: known gaps

## Namespace aliases

`namespace short_name = detail;` names a namespace declared elsewhere and is
not recorded. A namespace itself is (package), and so are `using` aliases
(type_alias) and C++20 concepts (interface).

## Declarations

A method declared in a class and defined elsewhere is recorded once, where it
is defined. A prototype without a body is not a definition here, except
a pure virtual function (`virtual int find(int) = 0;`), which is the member an
interface declares.

## Conditional compilation

An `#if` group that cuts a declaration apart (see `conditional.cc`) is read
with one branch: the first that is not `#if 0`, with two groups that test one
macro read in the same world. A definition that exists only in a branch that
is not kept is not extracted; the number of branches blanked is in the file's
stored parse text. A group whose branches are each a complete declaration
is not touched, and both branches are extracted.

Not helped: a macro call written as a statement with braces in its arguments
(`BM_DEFINE_kvpairs(benchmark_context, {});`), which leaves one error node
over everything before it, and a long run of `FMT_`-style macro calls with no
semicolon before an `#if`.
