# Fish: known gaps

- `alias g greet` and `abbr -a gl greet` make a command and are not definitions.
- A function named by a variable (`function $name`) has no name to record, and a
  call through one (`$cmd`) names nothing.
- A function handed to another command (`complete -a "(__list)"`, `trap`) is text
  inside a string and is not a call.
- A call of a function in another file rests on the name alone: Fish loads
  `functions/<name>.fish` by itself, and `source` is not read.
