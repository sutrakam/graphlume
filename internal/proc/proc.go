// Package proc answers whether a process named by a pid read from a state,
// owner or lease file still runs. Every package that decides whether such a
// pid's holder is gone asks it, so one pid is never judged dead by one and
// alive by another.
//
// The rule is the same on every OS: a process is dead only when the OS says
// no process has that pid (or it has exited); any other answer, such as one
// this user may not signal or open, means it may still run, and its files
// are left alone.
package proc
