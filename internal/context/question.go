package context

import (
	"regexp"
	"strings"
	"unicode"
)

// QuestionKind is the shape of a context task: a narrow lookup, or an open
// change. ParseTask still extracts retrieval terms; Classify decides whether
// the assembler should walk the whole neighbourhood or answer the lookup.
type QuestionKind string

const (
	QuestionDefinition QuestionKind = "definition"
	QuestionCallers    QuestionKind = "callers"
	QuestionTests      QuestionKind = "tests"
	QuestionTask       QuestionKind = "task"
)

// Question is a task classified before graph expansion.
//
// The existing Intent type is the retrieval grammar (terms, identifiers,
// verbs). Question is the routing decision on top of that grammar.
type Question struct {
	Kind    QuestionKind
	Subject string
	Action  string
}

// Narrow reports whether the question names one symbol and asks a lookup
// the dedicated tools already answer.
func (q Question) Narrow() bool {
	return q.Subject != "" && (q.Kind == QuestionDefinition || q.Kind == QuestionCallers || q.Kind == QuestionTests)
}

var (
	callersWho   = regexp.MustCompile(`(?i)\b(?:who|what)\s+calls\s+(.+)$`)
	callersOf    = regexp.MustCompile(`(?i)\bcallers?\s+of\s+(.+)$`)
	definedWhere = regexp.MustCompile(`(?i)\bwhere\s+is\s+(.+?)\s+defined\b`)
	definitionOf = regexp.MustCompile(`(?i)\bdefinition\s+of\s+(.+)$`)
	testsCover   = regexp.MustCompile(`(?i)\b(?:which\s+)?tests?\s+(?:cover|for|of)\s+(.+)$`)
	testsWhich   = regexp.MustCompile(`(?i)\bwhich\s+tests\s+cover\s+(.+)$`)
)

// Classify reads a plain-English task and returns the lookup it is, or an
// open task. No model is called. A lookup whose subject cannot be read is
// an open task.
func Classify(task string) Question {
	task = strings.TrimSpace(task)
	if task == "" {
		return Question{Kind: QuestionTask}
	}
	if m := testsWhich.FindStringSubmatch(task); m != nil {
		return lookup(QuestionTests, m[1])
	}
	if m := testsCover.FindStringSubmatch(task); m != nil {
		return lookup(QuestionTests, m[1])
	}
	if m := callersWho.FindStringSubmatch(task); m != nil {
		return lookup(QuestionCallers, m[1])
	}
	if m := callersOf.FindStringSubmatch(task); m != nil {
		return lookup(QuestionCallers, m[1])
	}
	if m := definedWhere.FindStringSubmatch(task); m != nil {
		return lookup(QuestionDefinition, m[1])
	}
	if m := definitionOf.FindStringSubmatch(task); m != nil {
		return lookup(QuestionDefinition, m[1])
	}

	in := ParseTask(task)
	q := Question{Kind: QuestionTask}
	if len(in.Verbs) > 0 {
		q.Action = in.Verbs[0]
	}
	if len(in.Identifiers) > 0 {
		q.Subject = in.Identifiers[0]
	} else {
		q.Subject = openSubject(task, in)
	}
	return q
}

func lookup(kind QuestionKind, raw string) Question {
	subject := cleanSubject(raw)
	if subject == "" {
		return Question{Kind: QuestionTask}
	}
	return Question{Kind: kind, Subject: subject}
}

func cleanSubject(raw string) string {
	raw = strings.TrimSpace(raw)
	raw = strings.Trim(raw, "?.!,;:\"'`")
	fields := strings.Fields(raw)
	if len(fields) == 0 {
		return ""
	}
	// "BeginRun in registry.go" — the first identifier-like token is the name.
	for _, f := range fields {
		tok := strings.Trim(f, "?.!,;:\"'`")
		if tok == "" {
			continue
		}
		if isIdentifierLike(tok) || looksLikeName(tok) {
			return tok
		}
	}
	return strings.Trim(fields[0], "?.!,;:\"'`")
}

func looksLikeName(tok string) bool {
	if tok == "" {
		return false
	}
	for _, r := range tok {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' || r == '.' {
			continue
		}
		return false
	}
	return true
}

// openSubject picks the noun an open task is about: the last content word
// in the sentence, not the alphabetically first term. "print a password
// from a config file" is about the password.
func openSubject(task string, in Intent) string {
	want := map[string]bool{}
	for _, t := range in.Terms {
		if t.Weight >= weightNoun {
			want[t.Text] = true
		}
	}
	skip := map[string]bool{"file": true, "files": true, "config": true, "code": true, "repository": true}
	var last string
	for _, tok := range fields(task) {
		lower := strings.ToLower(strings.Trim(tok, "?.!,;:\"'`"))
		if want[lower] && !skip[lower] {
			last = lower
		}
	}
	if last != "" {
		return last
	}
	if len(in.Terms) > 0 {
		return in.Terms[0].Text
	}
	return ""
}
