package mcp

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"regexp"
	"strings"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// refusal answers a call that is turned down.
type refusal func() (*sdk.CallToolResult, *Response, error)

// checkReplaced refuses an edited file that holds a placeholder the original
// did not: the editors that replace code would delete the code it stands for.
// Then it is checkEdited.
func checkReplaced(ctx context.Context, path string, before, after []byte) refusal {
	if line := newPlaceholder(string(before), string(after)); line != "" {
		return func() (*sdk.CallToolResult, *Response, error) {
			return failEcho("placeholder",
				"Nothing was written: the text stands for code it does not contain, and writing it would delete that code. Pass the complete new code.",
				"the edit holds a placeholder comment"+errEvidenceTail, line)
		}
	}
	return checkEdited(ctx, path, before, after)
}

// checkEdited refuses an edited file that has more syntax errors than the
// original. Every symbol editor calls it on the bytes it is about to write, a
// dry run included, so a preview never shows an edit that would be refused.
func checkEdited(ctx context.Context, path string, before, after []byte) refusal {
	// A file that was already broken may be edited while the edit adds no error.
	count, line, ok := syntaxErrorCount(ctx, path, after)
	if !ok || count == 0 {
		return nil
	}
	if was, _, _ := syntaxErrorCount(ctx, path, before); count <= was {
		return nil
	}
	return func() (*sdk.CallToolResult, *Response, error) {
		return failWith("syntax_error",
			"The edit would leave the file unparseable, so nothing was written. Fix the new code (balanced brackets, complete statements) and call again.",
			"%s would not parse after the edit (first error near line %d)", path, line)
	}
}

// commentLine is a line that is a comment and nothing else, in the forms
// indexed languages use; its group is the comment's text. A line inside a
// block comment is left out: an ellipsis there is prose or an example.
var commentLine = regexp.MustCompile(`^\s*(?://+|#+|--+|;+|%+|/\*+|<!--|\{/\*+|"""|''')\s*(.*?)\s*(?:\*+/\}?|-->|"""|''')?\s*$`)

// elision is comment text that stands for code left out. An ellipsis alone, or
// one beside words for the code that was there; or those words by themselves.
var elision = regexp.MustCompile(`(?i)^(?:` +
	`(?:\.{3,}|…)` +
	`|(?:\.{3,}|…)\s*(?:(?:the|your|all|other)\s+)*(?:rest|remaining|remainder|existing|previous|original|same|unchanged|other|more|keep)\b.*` +
	`|(?:(?:the|your|all)\s+)*(?:rest|remaining|remainder|existing|original|unchanged)\b(?:\s+\w+){0,4}\s*(?:\.{3,}|…)` +
	`|(?:the\s+)?(?:rest|remainder)\s+of\s+(?:the\s+)?(?:code|function|method|class|body|file|implementation|logic)(?:\s+(?:is|here|unchanged|stays|remains|as|before|the|same|continues))*` +
	`|(?:existing|remaining|original|previous)\s+(?:code|body|implementation|logic)(?:\s+(?:here|unchanged|as before|stays|remains|goes here|continues))+` +
	`|(?:todo:?\s*)?(?:your|add|insert)\s+(?:code|implementation|logic)\s+here` +
	`|(?:todo:?\s*)?(?:implementation|code|logic|body)\s+goes\s+here` +
	`)\s*[.!]?$`)

// newPlaceholder returns the first placeholder line of after that before does
// not have as often, or "".
func newPlaceholder(before, after string) string {
	had := map[string]int{}
	for _, l := range placeholders(before) {
		had[l]++
	}
	for _, l := range placeholders(after) {
		if had[l]--; had[l] < 0 {
			return l
		}
	}
	return ""
}

func placeholders(text string) []string {
	var out []string
	for line := range strings.Lines(text) {
		if m := commentLine.FindStringSubmatch(strings.TrimRight(line, "\r\n")); m != nil && elision.MatchString(m[1]) {
			out = append(out, strings.TrimSpace(line))
		}
	}
	return out
}

// symbolHash names the text of a symbol: its lines start to end of text, which
// uses "\n" line endings.
func symbolHash(text string, start, end int) string {
	sum := sha256.Sum256([]byte(symbolLines(text, start, end)))
	return hex.EncodeToString(sum[:8])
}

// symbolLines is lines start to end, 1-based and inclusive, of text.
func symbolLines(text string, start, end int) string {
	lines := strings.Split(text, "\n")
	if start < 1 || start > end || end > len(lines) {
		return ""
	}
	return strings.Join(lines[start-1:end], "\n")
}

// checkSymbolHash refuses an edit of a symbol that is not the one the caller
// read. want is the symbol_hash read_symbol gave, or "" from a caller that
// asks for no check.
func checkSymbolHash(want, name, text string, start, end int) refusal {
	want = strings.ToLower(strings.TrimSpace(want))
	if want == "" || want == symbolHash(text, start, end) {
		return nil
	}
	return func() (*sdk.CallToolResult, *Response, error) {
		return failWith("symbol_changed",
			"Nothing was written. Read the symbol again (graphlume action='read_symbol'), redo the edit against what it holds now, and pass the new symbol_hash.",
			"%s is not the text symbol_hash names: it changed since it was read", name)
	}
}
