# COBOL: known gaps

- A program is read as free format when it says so (`>>SOURCE FORMAT IS FREE`,
  `$SET SOURCEFORMAT"FREE"`) or when its first heading starts before column 8. A
  copybook has no heading, so a free-format one is read as fixed format and
  gives nothing.
- What an `EXEC SQL` or `EXEC CICS` block does is not read: a program that
  `EXEC CICS LINK` names is no call.
