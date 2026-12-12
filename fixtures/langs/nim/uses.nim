import ./helpers

proc shout(s: string): string =
  s.toUpperAscii

proc greet*(name: string): string =
  shout(name)
