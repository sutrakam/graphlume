# Common Lisp: known gaps

## Calls

- A function named and not called (`#'total`, handed to `mapcar`) is not recorded as
  a use of it.
- A list handed to a macro of the project is read as a call. Where the macro takes
  it as names or data, it is a wrong one if a function of that name exists.
