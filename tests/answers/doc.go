// Package answers holds end-to-end checks of what an answer says first when the
// index could not see everything: a callers or references answer that comes
// back empty while the index is part built, stale, or blind to some files must
// open with a lead word (UNKNOWN, INCOMPLETE and the rest), never a bare zero.
//
// Each case builds a real index with the CLI in-process and asks the same
// question twice: as a person does (`graphlume callers`) and as an agent does
// (`graphlume tool call callers`, the in-process path MCP and REST share).
package answers
