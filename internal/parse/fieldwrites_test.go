package parse

import (
	"context"
	"testing"
)

// writeRefs parses src and returns the write references as "receiver.name".
func writeRefs(t *testing.T, file, src string) map[string]bool {
	t.Helper()
	p := NewRegistry().ForFile(file)
	if p == nil {
		t.Fatalf("no parser for %s", file)
	}
	res, err := p.Parse(context.Background(), file, []byte(src))
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for _, r := range res.References {
		if r.Kind == WriteKind {
			got[r.Receiver+"."+r.Name] = true
		}
	}
	return got
}

func TestFieldWritersGo(t *testing.T) {
	src := "package p\nvar total int\ntype S struct{ count, other int }\n" +
		"func (s *S) Inc() {\n\ts.count++\n\ts.other = 2\n\ttotal += 3\n\tx := s.count\n\t_ = x\n}\n"
	got := writeRefs(t, "t.go", src)
	for _, want := range []string{"s.count", "s.other", ".total"} {
		if !got[want] {
			t.Errorf("missing write %q in %v", want, got)
		}
	}
	if got[".x"] || len(got) != 3 {
		t.Errorf("declarations and reads must not be writes: %v", got)
	}
	res, _ := NewRegistry().ForFile("t.go").Parse(context.Background(), "t.go", []byte(src))
	fields := 0
	for _, s := range res.Symbols {
		if s.Kind == "field" && (s.Name == "count" || s.Name == "other") {
			fields++
		}
	}
	if fields != 2 {
		t.Errorf("go struct fields should be symbols, got %d", fields)
	}
}

func TestFieldWritersTS(t *testing.T) {
	src := "let total = 0;\nclass S {\n  count = 0;\n  inc() {\n    this.count += 1;\n    this.other = 2;\n    total = 3;\n    total++;\n    const y = this.count;\n  }\n}\n"
	got := writeRefs(t, "t.ts", src)
	for _, want := range []string{"this.count", "this.other", ".total"} {
		if !got[want] {
			t.Errorf("missing write %q in %v", want, got)
		}
	}
	if len(got) != 3 {
		t.Errorf("reads and declarations must not be writes: %v", got)
	}
}
