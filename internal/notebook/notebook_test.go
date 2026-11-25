package notebook

import (
	"strings"
	"testing"
)

// saved is a notebook as Jupyter writes it: one source line per JSON line.
const saved = `{
 "cells": [
  {
   "cell_type": "markdown",
   "metadata": {},
   "source": [
    "# Area\n",
    "def not_code(): pass"
   ]
  },
  {
   "cell_type": "code",
   "execution_count": 1,
   "metadata": {},
   "outputs": [
    {"name": "stdout", "output_type": "stream", "text": ["def from_output(): pass\n"]}
   ],
   "source": [
    "import math\n",
    "%matplotlib inline\n",
    "!pip install numpy\n",
    "math.sqrt?\n",
    "def area(r):\n",
    "    return math.pi * r * r"
   ]
  },
  {
   "cell_type": "code",
   "metadata": {},
   "source": [
    "%%bash\n",
    "echo hi && ls\n"
   ]
  }
 ],
 "metadata": {},
 "nbformat": 4,
 "nbformat_minor": 5
}`

// lineOfText returns the 1-based line of src that contains needle.
func lineOfText(t *testing.T, src, needle string) int {
	t.Helper()
	for i, l := range strings.Split(src, "\n") {
		if strings.Contains(l, needle) {
			return i + 1
		}
	}
	t.Fatalf("%q not found", needle)
	return 0
}

func TestToPythonKeepsEveryLineWhereTheNotebookHasIt(t *testing.T) {
	t.Parallel()
	py, ok := ToPython([]byte(saved))
	if !ok {
		t.Fatal("ToPython refused a notebook Jupyter wrote")
	}
	got := strings.Split(string(py), "\n")
	if want := strings.Count(saved, "\n") + 1; len(got) != want {
		t.Fatalf("converted text has %d lines, the notebook %d", len(got), want)
	}
	for _, code := range []string{"import math", "def area(r):", "    return math.pi * r * r"} {
		ln := lineOfText(t, saved, strings.TrimSpace(code))
		if got[ln-1] != code {
			t.Errorf("line %d = %q, want %q", ln, got[ln-1], code)
		}
	}
	text := string(py)
	for _, absent := range []string{"not_code", "from_output", "%matplotlib", "!pip", "math.sqrt?", "%%bash", "echo hi"} {
		if strings.Contains(text, absent) {
			t.Errorf("converted text holds %q, which is not Python code", absent)
		}
	}
}

func TestToPythonRefusesWhatItCannotAlign(t *testing.T) {
	t.Parallel()
	for name, src := range map[string]string{
		"one string per cell":     `{"cells":[{"cell_type":"code","source":"import os\nos.getcwd()\n"}]}`,
		"two lines per JSON line": `{"cells":[{"cell_type":"code","source":["a = 1\n","b = 2\n"]}]}`,
		"not JSON":                `def f(): pass`,
		"no code":                 `{"cells":[{"cell_type":"markdown","source":["# x\n"]}]}`,
		"only magics":             "{\"cells\":[{\"cell_type\":\"code\",\"source\":[\n\"%%sql\\n\",\n\"select 1\"\n]}]}",
		"truncated":               `{"cells":[{"cell_type":"code","source":["a = 1\n"`,
	} {
		if py, ok := ToPython([]byte(src)); ok {
			t.Errorf("%s: converted to %q, want refused", name, py)
		}
	}
}

// TestToPythonAcceptsASingleLineCell: one string is one line when it has no
// newline inside, which is how a one-line cell is often saved.
func TestToPythonAcceptsASingleLineCell(t *testing.T) {
	t.Parallel()
	src := "{\"cells\": [\n{\"cell_type\": \"code\", \"source\":\n\"x = 1\"\n}]}"
	py, ok := ToPython([]byte(src))
	if !ok {
		t.Fatal("refused a one-line cell")
	}
	if got := strings.Split(string(py), "\n"); got[2] != "x = 1" {
		t.Errorf("line 3 = %q, want x = 1 (all: %q)", got[2], got)
	}
}

func FuzzToPython(f *testing.F) {
	f.Add([]byte(saved))
	f.Add([]byte(`{"cells":[{"cell_type":"code","source":[1,2]}]}`))
	f.Fuzz(func(t *testing.T, src []byte) {
		py, ok := ToPython(src)
		if ok && strings.Count(string(py), "\n") != strings.Count(string(src), "\n") {
			t.Fatalf("line count changed: %d -> %d", strings.Count(string(src), "\n"), strings.Count(string(py), "\n"))
		}
	})
}
