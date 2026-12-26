# Starlark: known gaps

`load(":defs.bzl", "my_rule")` is recorded as a call of `load` and gives no
import row, so a rule used in one file is not linked to the .bzl file that
makes it. The label has to be mapped to a file (`//pkg:x.bzl`, `:x.bzl`) and the
resolver has no rules for this language's imports yet.
