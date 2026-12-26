# Rego: known gaps

- A rule read as a value (`allow` in `not allow`, `data.lib.limits`) is no call,
  and no relationship is recorded for it.
- A rule named by a path (`foo.bar := 1`) is recorded under its first name.
- Imports are not read, so a call of another package's rule
  (`data.lib.is_admin(user)`) rests on the name.
