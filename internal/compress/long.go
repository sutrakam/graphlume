package compress

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/sutrakam/graphlume/internal/relazy"
)

const (
	// maxSkim is how many bytes of lines are kept from a part not read whole,
	// and maxLook how much of it is looked through for them. Past either, the
	// lines are only counted.
	maxSkim = 128 << 10
	maxLook = 32 << 20
	// skimStopped is the line that says the look was not to the end.
	skimStopped = "[... the lines after this one were not looked through ...]"
)

// Skim stands for a part of a command's output that is too long to be read
// whole: the lines in it that tell of a failure, or for a diff the names of
// its files, with every gap counted.
func Skim(r io.Reader, args []string) (string, error) { return skim(r, isDiff(args)) }

func skim(r io.Reader, diff bool) (string, error) {
	var b strings.Builder
	lines, size, looked, stopped := 0, 0, 0, false
	gap := func() {
		if size > 0 {
			b.WriteString(Gap(lines, size) + "\n")
		}
		lines, size = 0, 0
	}
	br := bufio.NewReaderSize(r, 64<<10)
	for first := true; ; {
		raw, err := br.ReadSlice('\n')
		if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, bufio.ErrBufferFull) {
			return "", err
		}
		// A line longer than the buffer comes in pieces, and none is one.
		whole := first && err == nil
		first = err == nil
		looked += len(raw)
		keep := false
		if whole && !stopped {
			l := strings.TrimRight(strings.ToValidUTF8(string(raw), "\uFFFD"), "\r\n")
			if keep = diff && fileHeader.MatchString(l) || !diff && Failing(clean(l)); keep {
				gap()
				b.WriteString(l + "\n")
			}
		}
		if !keep {
			size += len(raw)
			if err == nil {
				lines++
			}
		}
		if !stopped && (looked > maxLook || b.Len() > maxSkim) {
			stopped = true
			gap()
			b.WriteString(skimStopped + "\n")
		}
		if errors.Is(err, io.EOF) {
			gap()
			return b.String(), nil
		}
	}
}

var (
	fileHeader = relazy.New(`^diff --(?:git|cc|combined) `)
	commitLine = relazy.New(`^commit [0-9a-f]{7,64}\b`)
)

// changedFile is the file a header line of a diff names.
func changedFile(header string) string {
	_, name, _ := strings.Cut(header, " --")
	_, name, _ = strings.Cut(name, " ")
	if i := strings.LastIndex(name, " b/"); i >= 0 {
		name = name[i+3:]
	} else if i := strings.LastIndex(name, ` "b/`); i >= 0 {
		name = strings.TrimSuffix(name[i+4:], `"`)
	} else if half := len(name) / 2; len(name)%2 == 1 && name[half] == ' ' && name[:half] == name[half+1:] {
		name = name[:half] // --no-prefix names it twice
	}
	return name
}

// budgetDiff fits a diff in limit bytes: its beginning and its end, and the
// names of the files a part of whose changes is not shown.
func budgetDiff(s string, limit int) string {
	names := 0
	for _, l := range strings.Split(s, "\n") {
		if fileHeader.MatchString(l) {
			names += len(changedFile(l)) + 2
		}
	}
	room := 0
	if names > 0 {
		room = min(names+64, limit/3)
	}
	f := newFit(s, limit-room)
	f.rest()
	var files []string
	seen := map[string]bool{}
	file := ""
	for i, l := range f.lines {
		switch {
		case fileHeader.MatchString(l):
			file = changedFile(l)
		case commitLine.MatchString(l):
			file = ""
		}
		if file != "" && !seen[file] && (!f.keep[i] || f.shortened[i] || omitted.MatchString(l)) {
			seen[file] = true
			files = append(files, file)
		}
	}
	if len(files) == 0 {
		return f.String()
	}
	noun := "files"
	if len(files) == 1 {
		noun = "file"
	}
	note := fmt.Sprintf("[changes left out of %d %s: ", len(files), noun)
	for i, name := range files {
		more := fmt.Sprintf(", and %d more]", len(files)-i)
		if i > 0 && len(note)+len(name)+len(more)+2 > room {
			return f.String() + "\n" + note + more[2:]
		}
		if i > 0 {
			note += ", "
		}
		note += name
	}
	return f.String() + "\n" + note + "]"
}
