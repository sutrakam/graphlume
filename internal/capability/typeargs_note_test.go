package capability

import (
	"fmt"
	"strings"
	"testing"
)

// TestRuledOutNoteNamesTheCallers: the note says how many callers of which
// member were left out, by which arguments, and names them, sorted and
// bounded.
func TestRuledOutNoteNamesTheCallers(t *testing.T) {
	n := DispatchNarrowing{
		Implemented: []string{"Order"},
		Member:      Symbol{Name: "save", FQN: "repo/Repo.java:repo.Repo#save"},
		RuledOut:    map[int64]bool{},
	}
	if got := n.RuledOutNote("repo.OrderRepo#save", nil); got != "" {
		t.Fatalf("nothing ruled out, note = %q, want empty", got)
	}
	for i := int64(1); i <= 12; i++ {
		n.RuledOut[i] = true
	}
	got := n.RuledOutNote("repo.OrderRepo#save", func(id int64) string { return fmt.Sprintf("caller%02d", id) })
	for _, want := range []string{"12 caller(s) of Repo.save", "repo.OrderRepo#save", "<Order>", "caller01, caller02", "caller10 and 2 more"} {
		if !strings.Contains(got, want) {
			t.Errorf("note %q lacks %q", got, want)
		}
	}
	if strings.Contains(got, "caller11") {
		t.Errorf("note %q names more than the bound", got)
	}
}

// TestRuledOutNoteNamesEveryImplementedList: an implementation that states
// the interface twice is named with both argument lists.
func TestRuledOutNoteNamesEveryImplementedList(t *testing.T) {
	n := DispatchNarrowing{
		Implemented: []string{"int", "long"},
		Member:      Symbol{Name: "Save", FQN: "repo/IRepo.cs:repo.IRepo#Save"},
		RuledOut:    map[int64]bool{1: true},
	}
	got := n.RuledOutNote("repo.OrderRepo#Save", func(int64) string { return "caller" })
	if !strings.Contains(got, "<int> or <long>") {
		t.Fatalf("note %q does not name both implemented argument lists", got)
	}
}
