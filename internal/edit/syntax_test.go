package edit

import "testing"

func TestVerifySyntaxPreCommitGate(t *testing.T) {
	good := []Prepared{{
		Path:  "pkg/foo/bar.go",
		after: []byte("package foo\n\nfunc Bar() int { return 1 }\n"),
	}}
	if err := VerifySyntax(good); err != nil {
		t.Fatalf("expected valid Go buffer to pass, got %v", err)
	}

	bad := []Prepared{{
		Path:  "pkg/foo/bar.go",
		after: []byte("package foo\n\nfunc Bar( { return 1 }\n"),
	}}
	if err := VerifySyntax(bad); err == nil {
		t.Fatalf("expected syntax error on broken Go buffer")
	}
}
