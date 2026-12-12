package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// precisionClaimDocs are the pages a reader takes figures from. A figure in
// any of them states how it was judged and on how many items, so a number
// measured by a heuristic judge, or on twelve items, cannot pass as a
// precision claim (docs/accuracy.md §Method).
var precisionClaimDocs = []string{
	"README.md",
	"BENCHMARKS.md",
	"docs/getting-started/quickstart.md",
	"docs/concepts/architecture.md",
	"docs/WHY_NOT_VECTOR_RAG.md",
	"docs/DESIGN_AND_ARCHITECTURE.md",
	"docs/FAQ.md",
}

var (
	percentRe   = regexp.MustCompile(`\b\d{1,3}(?:\.\d+)?\s?%`)
	accuracyRe  = regexp.MustCompile(`(?i)\b(precision|recall|accura(?:te|cy)|correct)\b|\b(exact|high|medium|low)\b[^.\n]{0,40}\b(tier|confidence)\b|\b(tier|confidence)\b[^.\n]{0,40}\b(exact|high|medium|low)\b`)
	tokenWordRe = regexp.MustCompile(`(?i)\btokens?\b`)
	savingRe    = regexp.MustCompile(`(?i)\b(fewer|saves?|saved|saving|savings|less|reduc\w*|cuts?)\b`)
	quantityRe  = regexp.MustCompile(`\d(?:[\d,.]*)\s?(?:%|x\b|×)`)
	htmlTagRe   = regexp.MustCompile(`<[^>]*>`)
	judgeTagRe  = regexp.MustCompile(`judge:\s*(compiler|scip|human|heuristic|llm)`)
	nTagRe      = regexp.MustCompile(`\bn\s?=\s?\d`)
	linkRe      = regexp.MustCompile(`\]\([^)]+\)`)
	subMsRe     = regexp.MustCompile(`(?i)sub-?\s?millisecond`)
	microbenchR = regexp.MustCompile(`(?i)micro-?benchmark`)
)

// claimBlocks splits markdown into blocks separated by blank lines; a fenced
// code block is one block and is never a claim.
func claimBlocks(text string) (blocks []string, starts []int, fenced []bool) {
	lines := strings.Split(text, "\n")
	var cur []string
	start, inFence := 0, false
	flush := func(i int, fence bool) {
		if len(cur) > 0 {
			blocks = append(blocks, strings.Join(cur, "\n"))
			starts = append(starts, start+1)
			fenced = append(fenced, fence)
		}
		cur, start = nil, i+1
	}
	for i, l := range lines {
		trim := strings.TrimSpace(l)
		if strings.HasPrefix(trim, "```") {
			if inFence {
				cur = append(cur, l)
				flush(i, true)
				inFence = false
				continue
			}
			flush(i, false)
			start, inFence = i, true
			cur = append(cur, l)
			continue
		}
		if inFence {
			cur = append(cur, l)
			continue
		}
		if trim == "" {
			flush(i, false)
			continue
		}
		cur = append(cur, l)
	}
	flush(len(lines), inFence)
	return blocks, starts, fenced
}

// tokenSavingClaim is a line that puts a quantity on a token saving:
// "80% fewer tokens", "saves 5x the tokens". A capability named "spend fewer
// tokens" states no figure and is not a claim.
func tokenSavingClaim(block string) bool {
	for _, l := range strings.Split(block, "\n") {
		if tokenWordRe.MatchString(l) && savingRe.MatchString(l) && quantityRe.MatchString(l) {
			return true
		}
	}
	return false
}

// precisionClaimViolations lists, for one document, every block whose figure
// lacks the tags §Method requires.
func precisionClaimViolations(name, text string) []string {
	blocks, starts, fenced := claimBlocks(text)
	var out []string
	tagged := func(i int, re *regexp.Regexp) bool {
		if re.MatchString(blocks[i]) {
			return true
		}
		return i+1 < len(blocks) && re.MatchString(blocks[i+1])
	}
	for i := range blocks {
		blocks[i] = htmlTagRe.ReplaceAllString(blocks[i], "")
	}
	for i, b := range blocks {
		if fenced[i] || strings.HasPrefix(strings.TrimSpace(b), "#") && !strings.Contains(b, "\n") {
			continue
		}
		where := fmt.Sprintf("%s:%d", name, starts[i])
		if percentRe.MatchString(b) && accuracyRe.MatchString(b) && (!tagged(i, judgeTagRe) || !tagged(i, nTagRe)) {
			out = append(out, where+": an accuracy figure without `judge:` and `n=` in its block or the next")
		}
		if tokenSavingClaim(b) && !linkRe.MatchString(b) && !tagged(i, nTagRe) {
			out = append(out, where+": a token-saving claim without a link to its measurement or an `n=`")
		}
		if subMsRe.MatchString(b) && !microbenchR.MatchString(b) {
			out = append(out, where+": \"sub-millisecond\" without saying it is a microbenchmark")
		}
	}
	return out
}

func TestPrecisionClaimLint(t *testing.T) {
	parallelTest(t)
	for name, c := range map[string]struct {
		text string
		bad  int
	}{
		"untagged precision":       {"Calls resolve with 96% precision.", 1},
		"tagged same block":        {"Calls resolve with 96% precision (judge: compiler, n=1204).", 0},
		"tagged next block":        {"| high | 96% precision |\n\n<sub>judge: compiler, n=1204</sub>", 0},
		"tag two blocks away":      {"96% precision.\n\nother\n\njudge: compiler n=5", 1},
		"heuristic judge is a tag": {"Low tier: 66% correct (judge: heuristic, n=280; not a precision claim).", 0},
		"percent without accuracy": {"Indexing is 40% faster.", 0},
		"fenced code is not prose": {"```\nprecision 96%\n```", 0},
		"token claim untagged":     {"GraphLume uses 80% fewer tokens on every read.", 1},
		"token claim linked":       {"It uses [80% fewer tokens](docs/BENCHMARKING.md#token-claims).", 0},
		"token capability":         {"#### 5. Spend fewer tokens\n\n| **Spend fewer tokens** | outlines |", 0},
		"html attribute":           {"<img alt=\"callers marked high confidence\" width=\"100%\">", 0},
		"sub-ms untagged":          {"Answers are sub-millisecond.", 1},
		"sub-ms microbenchmark":    {"Lookups are sub-millisecond in a microbenchmark.", 0},
	} {
		if got := precisionClaimViolations("x.md", c.text); len(got) != c.bad {
			t.Errorf("%s: %d violations, want %d: %v", name, len(got), c.bad, got)
		}
	}
}

// TestDocsPrecisionClaimsAreTagged runs the lint on the pages readers quote.
func TestDocsPrecisionClaimsAreTagged(t *testing.T) {
	parallelTest(t)
	var all []string
	for _, rel := range precisionClaimDocs {
		b, err := os.ReadFile(filepath.Join("..", "..", filepath.FromSlash(rel)))
		if os.IsNotExist(err) && rel != "README.md" {
			continue // a superseded page the public tree leaves out
		}
		if err != nil {
			t.Fatal(err)
		}
		all = append(all, precisionClaimViolations(rel, string(b))...)
	}
	for _, v := range all {
		t.Error(v)
	}
}
