package pipeline

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/parse"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// TestClockStoppedFileIsReadAgain: a file whose parse the wall clock stopped
// holds a verdict about the machine, not the file. The next refresh must read
// it again even though its bytes are unchanged; before, it was "unchanged"
// and kept its empty or partial symbol set until someone edited it.
func TestClockStoppedFileIsReadAgain(t *testing.T) {
	var b strings.Builder
	b.WriteString("package p\n\n")
	for i := range 20000 {
		fmt.Fprintf(&b, "func Fn%d(x int) int { return x + %d }\n", i, i)
	}
	h := newHarnessWithOptions(t, map[string]string{"big.go": b.String()}, nil,
		Options{Parsers: parse.NewRegistry(parse.WithParseCeiling(time.Millisecond))})

	files, err := h.reg.Files(t.Context(), h.runID)
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 1 || !model.ParseErrorDependsOnRun(files[0].ParseError) {
		t.Fatalf("precondition: the first index must record a wall-clock stop; files=%+v", files)
	}
	if _, ok := h.symbolNames()["Fn19999"]; ok {
		t.Fatal("precondition: the stopped parse reached the last function")
	}

	stats := h.sync()
	if stats.Modified != 1 {
		t.Errorf("refresh: %+v, want the clock-stopped file read again", stats)
	}
	if _, ok := h.symbolNames()["Fn19999"]; !ok {
		t.Error("after the refresh the file still lacks the symbols the clock cut off")
	}
	files, err = h.reg.Files(t.Context(), h.runID)
	if err != nil {
		t.Fatal(err)
	}
	if model.ParseErrorDependsOnRun(files[0].ParseError) {
		t.Errorf("the re-read file is still marked run-dependent: %q", files[0].ParseError)
	}
}
