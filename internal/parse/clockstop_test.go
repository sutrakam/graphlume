package parse

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/odvcencio/gotreesitter/grammars"

	"github.com/sutrakam/graphlume/internal/grammarset"
	"github.com/sutrakam/graphlume/pkg/model"
)

// TestFirstParseOfAGrammarIsOffTheClock: the first parse in a grammar builds
// the parser's tables, which for Kotlin takes hundreds of milliseconds (seconds
// under the race detector) where the parse of a small file takes one. Charged
// to the file that happened to come first, a loaded machine stopped that parse
// at byte 0 and the file was indexed with no symbols. A fresh Language value
// stands for a grammar no parse in this process has touched yet; its first
// file, under an allowance a hundred times what the parse itself needs, must
// read whole.
func TestFirstParseOfAGrammarIsOffTheClock(t *testing.T) {
	entry := grammarset.DetectLanguageByName("kotlin")
	if entry == nil {
		t.Fatal("no kotlin grammar")
	}
	lang, err := grammars.LoadLanguage(entry.Name, grammarset.BlobByName(entry.Name))
	if err != nil || lang == nil {
		t.Fatalf("load kotlin: %v", err)
	}
	cfg := defaultParserConfig
	cfg.ceiling = 100 * time.Millisecond * probeScale
	p := buildGenericParser(*entry, cfg, lang)
	if p.initErr != nil {
		t.Fatal(p.initErr)
	}

	src := []byte("package demo.util\n\nclass StringHelper {\n    fun transform(s: String): String = s.uppercase()\n}\n")
	res, err := p.Parse(context.Background(), "Helper.kt", src)
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != StatusOK || !hasSymbol(res, "StringHelper", "") || !hasSymbol(res, "transform", "") {
		t.Fatalf("status=%s reason=%q err=%v symbols=%d: the first file of the grammar was not read whole",
			res.Status, res.Reason, res.Err, len(res.Symbols))
	}
}

// TestClockStopIsMarkedRunDependent: a parse the wall clock stopped says so in
// a form the index can act on (model.ParseErrorDependsOnRun), so the next
// index reads the file again instead of keeping a verdict that came from how
// busy the machine was. A work-limit stop, which the same bytes always hit,
// is not marked.
func TestClockStopIsMarkedRunDependent(t *testing.T) {
	src := []byte(manyGoFuncs(20000))

	timed, err := NewRegistry(WithParseCeiling(time.Millisecond)).ForFile("big.go").Parse(context.Background(), "big.go", src)
	if err != nil {
		t.Fatal(err)
	}
	if timed.Status != StatusPartial || timed.Reason != model.ParseReasonBudgetExceeded ||
		!strings.Contains(timed.Err.Error(), "wall-clock") {
		t.Fatalf("precondition: status=%s reason=%q err=%v, want a wall-clock stop", timed.Status, timed.Reason, timed.Err)
	}
	if !model.ParseErrorDependsOnRun(timed.Err.Error()) {
		t.Errorf("a wall-clock stop is not marked run-dependent: %v", timed.Err)
	}

	worked, err := NewRegistry(WithIterationLimit(500)).ForFile("big.go").Parse(context.Background(), "big.go", src)
	if err != nil {
		t.Fatal(err)
	}
	if worked.Reason != model.ParseReasonBudgetExceeded {
		t.Fatalf("precondition: reason=%q err=%v, want a work-limit stop", worked.Reason, worked.Err)
	}
	if model.ParseErrorDependsOnRun(worked.Err.Error()) {
		t.Errorf("a work-limit stop is marked run-dependent: %v", worked.Err)
	}
}

// TestClockStopCarriesItsAllowance: a parse the wall clock stopped names the
// allowance it ran under (Result.ClockLimit), and the registry reports the same
// allowance for the same language and size (ParseAllowance), so the index can
// tell a later run with a larger allowance from one with the same. A stop the
// clock did not make carries none.
func TestClockStopCarriesItsAllowance(t *testing.T) {
	src := []byte(manyGoFuncs(20000))
	reg := NewRegistry(WithParseCeiling(time.Millisecond))
	timed, err := reg.ForFile("big.go").Parse(context.Background(), "big.go", src)
	if err != nil {
		t.Fatal(err)
	}
	if !model.ParseErrorDependsOnRun(timed.Err.Error()) {
		t.Fatalf("precondition: err=%v, want a wall-clock stop", timed.Err)
	}
	allowed, ok := ParseAllowance(reg, "go", len(src))
	if !ok || timed.ClockLimit != time.Millisecond || allowed != timed.ClockLimit {
		t.Errorf("ClockLimit=%s, ParseAllowance=%s,%v; want both the 1ms ceiling", timed.ClockLimit, allowed, ok)
	}
	if def, _ := ParseAllowance(NewRegistry(), "go", len(src)); def <= time.Millisecond {
		t.Errorf("default allowance %s is not above the 1ms one", def)
	}

	worked, err := NewRegistry(WithIterationLimit(500)).ForFile("big.go").Parse(context.Background(), "big.go", src)
	if err != nil {
		t.Fatal(err)
	}
	if worked.ClockLimit != 0 {
		t.Errorf("a work-limit stop carries ClockLimit %s", worked.ClockLimit)
	}
}
