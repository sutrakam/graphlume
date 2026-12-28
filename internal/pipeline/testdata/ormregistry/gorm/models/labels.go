package models

type Label struct{ Prefix string }

type Notice struct{ ID uint }

// Neither names a table: the first is built at run time, the second takes an
// argument and returns something else.
func (l Label) TableName() string { return l.Prefix + "labels" }

func (Notice) TableName(i int) int { return i }
