# Arduino: forms that are not extracted

- **An object built with a name that no longer looks like one**: `Led led(PIN);`
  has the shape of a prototype. It is a variable when every argument is a bare
  name that is not a type of this file, `String` or a name ending in `_t`, so
  `Foo make(Bar);`, a prototype whose `Bar` comes from a header, is recorded as
  a variable too.
- **A `const char *p`** is recorded as a constant, although only the pointee is
  const; the grammar gives the same `type_qualifier` node either way.
- **Static data members defined outside their class** (`int Sensor::count = 0;`):
  the declarator is a qualified identifier, not a name; the in-class
  declaration (`static int count;`) is the field that is extracted.
- **Enumerators** (`OFF`, `ON`) and **function-pointer variables**
  (`void (*cb)(int) = 0;`) are not definitions here; a function-pointer
  typedef is.
- **Prototypes are recorded as well as definitions**, so a function declared
  and defined in one sketch appears twice (once per line).
