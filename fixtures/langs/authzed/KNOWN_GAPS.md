# Authzed: known gaps

The grammar does not read a string in single quotes, a name with a number in
it or the caveat type `ipaddress`. Each is overwritten before the parse
(`authzedReadable`), so none of them loses a definition; the names are read from
the file as written.

## Not extracted by choice

Subject types, `with` caveat references, and names used inside permission
expressions. Prefixed definition names such as `project/folder` are extracted
whole.
