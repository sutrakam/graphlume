package parse

import (
	"fmt"
	"testing"
)

func TestBashForWithoutInDoesNotCostTheRestOfTheScript(t *testing.T) {
	src := "#!/bin/sh\nmain() {\n  for arg do\n    echo \"$arg\"\n  done\n}\nafter() {\n  echo hi\n}\n"
	res := parse(t, "run.sh", src)
	if res.Status != StatusOK {
		t.Fatalf("status %v with %d error nodes", res.Status, res.ErrorNodes)
	}
	line := 0
	for _, s := range res.Symbols {
		if s.Name == "after" {
			line = s.Range.Start.Line
		}
	}
	if line != 7 {
		t.Errorf("after is defined at line %d, want 7", line)
	}
}

func TestBashMaskLeavesNormalLoops(t *testing.T) {
	for name, src := range map[string]string{
		"with in":      "for arg in a b c; do echo $arg; done\n",
		"c style":      "for ((i=0;i<3;i++)); do echo $i; done\n",
		"short name":   "for i do echo $i; done\n",
		"in a comment": "# for arg do\n",
	} {
		if spans := findBashForWithoutIn([]byte(src)); len(spans) != 0 {
			t.Errorf("%s: %d span(s), want none", name, len(spans))
		}
	}
	spans := findBashForWithoutIn([]byte("  for arg do\n"))
	if len(spans) != 1 || string(spans[0].repl) != "while :;do" || spans[0].start != 2 {
		t.Errorf("a loop without in: %+v", spans)
	}
}

func TestBashParamMessageDoesNotCostTheFunction(t *testing.T) {
	src := "#!/bin/bash\nmint() {\n    local role=\"${1:?mint: ROLE is required (ADMIN|CENTRAL|FE|AM)}\"\n    echo \"$role\"\n}\nafter() {\n    echo hi\n}\n"
	res := parse(t, "lib.sh", src)
	if res.Status != StatusOK {
		t.Fatalf("status %v with %d error nodes", res.Status, res.ErrorNodes)
	}
	found := false
	for _, s := range res.Symbols {
		found = found || s.Name == "after"
	}
	if !found {
		t.Error("the function after the expansion was lost")
	}
}

func TestBashParamMessageMaskStaysInsideTheMessage(t *testing.T) {
	for name, src := range map[string]string{
		"no message":      "x=${1:-default (a|b)}\n",
		"plain":           "echo ${name} | grep x\n",
		"in a comment":    "# ${1:?use (a|b)}\n",
		"after a comment": "echo hi # ${1:?use (a|b)}\n",
	} {
		if spans := findBashParamMessages([]byte(src)); len(spans) != 0 {
			t.Errorf("%s: %d span(s), want none", name, len(spans))
		}
	}
	src := []byte("x=${1:?a (b|c)} | cat\n")
	spans := findBashParamMessages(src)
	if len(spans) != 3 {
		t.Fatalf("want the ( | ) of the message only, got %+v", spans)
	}
	for _, sp := range spans {
		if sp.start < 7 || sp.start > 13 {
			t.Errorf("a character outside the message was masked: %d", sp.start)
		}
	}
}

// Cut from nvm.sh: a case pattern with a glob in front of a single-quoted space
// read as an error to the end of the file, and nvm.sh lost `nvm` itself and
// fourteen other functions.
func TestBashCasePatternGlobQuoteDoesNotCostTheRestOfTheScript(t *testing.T) {
	src := `nvm_version() {
  while :; do
    case "${NVM_PATTERN}" in
      '--lts '*)
        NVM_LTS_FILTER='*'
      ;;
      --only=*' '*)
        NVM_ONLY_ALIAS="${NVM_PATTERN%% *}"
      ;;
      *) break ;;
    esac
    NVM_PATTERN="${NVM_PATTERN#* }"
  done
}

nvm_auto() {
  case "${NVM_DEFAULT_TARGET}" in
    '--lts '* | --lts=*' '*) NVM_DEFAULT_NEEDS_LTS_STATUS=1 ;;
    *) ;;
  esac
}

nvm() {
  nvm_version "$@"
}
`
	res := parse(t, "nvm.sh", src)
	if res.ErrorNodes != 0 {
		t.Errorf("%d error nodes, want 0", res.ErrorNodes)
	}
	wantList(t, "definitions", defList(res), []string{"1 function nvm_version", "16 function nvm_auto", "23 function nvm"})
}

func TestBashCasePatternGlobQuoteMaskSwapsOnlyThoseQuotes(t *testing.T) {
	src := "  --only=*' '*)\n  'a b')\n  x*'$v w')\n  echo a*' 'b)\n  -*'a b'|c)\n"
	var got []int
	for _, sp := range findBashCaseGlobQuotes([]byte(src)) {
		if string(sp.repl) != `"` {
			t.Errorf("span at %d writes %q, want a double quote", sp.start, sp.repl)
		}
		got = append(got, sp.start)
	}
	// the quotes of `--only=*' '*)` and of `-*'a b'|c)`
	want := []int{10, 12, 56, 60}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("spans at %v, want %v", got, want)
	}
}
