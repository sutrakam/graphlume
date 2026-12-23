// agent-tokens compares what an agent reads to start a task with grep and
// whole-file reads against what one GraphLume answer is: `pack` for the
// exploration tasks, `changes view=review` for the review tasks.
//
//	go run ./scripts/bench/agent-tokens -bin ./graphlume -project . > agent-tokens.json
//
// The project must be a git checkout and already indexed. Both numbers are
// bytes of text, not tokens: no conversion is applied. The baseline for an
// exploration task is the output of `git grep -n -E <pattern>` plus the
// whole files the task names (the ones an agent opens after the grep). The
// baseline for a review task is `git diff <base>` plus the whole changed
// non-test Go files. The exit status is non-zero unless the GraphLume answer
// is smaller on at least -min-wins tasks.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

type task struct {
	ID   string   `json:"id"`
	Kind string   `json:"kind"`
	Task string   `json:"task"`
	Grep string   `json:"grep,omitempty"`
	Read []string `json:"read,omitempty"`
	Base string   `json:"base,omitempty"`
}

type taskFile struct {
	Budget int    `json:"budget"`
	Tasks  []task `json:"tasks"`
}

// Report is the JSON the bench prints.
type Report struct {
	Build         string   `json:"build"`
	Head          string   `json:"head"`
	Budget        int      `json:"pack_budget_tokens"`
	Results       []Result `json:"results"`
	BaselineTotal int      `json:"baseline_total_bytes"`
	AnswerTotal   int      `json:"graphlume_total_bytes"`
	Wins          int      `json:"smaller_on"`
	Tasks         int      `json:"tasks"`
}

func main() {
	bin := flag.String("bin", "graphlume", "graphlume binary")
	project := flag.String("project", ".", "indexed git checkout")
	tfile := flag.String("tasks", "scripts/bench/agent-tokens/tasks.json", "task set")
	minWins := flag.Int("min-wins", 8, "tasks the GraphLume answer must be smaller on")
	flag.Parse()
	if err := run(*bin, *project, *tfile, *minWins); err != nil {
		fmt.Fprintln(os.Stderr, "agent-tokens:", err)
		os.Exit(1)
	}
}

func run(bin, project, tfile string, minWins int) error {
	raw, err := os.ReadFile(tfile) //nolint:gosec // G304: the task file the operator names with -tasks
	if err != nil {
		return err
	}
	var tf taskFile
	if err := json.Unmarshal(raw, &tf); err != nil {
		return fmt.Errorf("%s: %w", tfile, err)
	}
	ctx := context.Background()
	cmd := exec.Command(bin, "--project", project, "serve", "--profile", "frontdoor") //nolint:gosec // G204: the binary the operator names with -bin; the arguments are fixed
	cmd.Env = append(os.Environ(), "GRAPHLUME_AUDIT_LOG=")
	sess, err := sdk.NewClient(&sdk.Implementation{Name: "agent-tokens", Version: "1"}, nil).
		Connect(ctx, &sdk.CommandTransport{Command: cmd}, nil)
	if err != nil {
		return fmt.Errorf("start serve: %w", err)
	}
	defer func() { _ = sess.Close() }()

	ver, _ := exec.Command(bin, "--version").Output() //nolint:gosec // G204: the binary the operator names with -bin
	head, _ := git(project, "rev-parse", "--short", "HEAD")
	rep := Report{Build: strings.TrimSpace(string(ver)), Head: strings.TrimSpace(head), Budget: tf.Budget, Tasks: len(tf.Tasks)}
	var rs []Result
	for _, t := range tf.Tasks {
		base, err := baseline(project, t)
		if err != nil {
			return fmt.Errorf("%s baseline: %w", t.ID, err)
		}
		args := map[string]any{"action": "pack", "query": t.Task, "budget": tf.Budget}
		if t.Kind == "review" {
			args = map[string]any{"action": "changes", "view": "review", "name": t.Base, "budget": tf.Budget}
		}
		res, err := sess.CallTool(ctx, &sdk.CallToolParams{Name: "graphlume", Arguments: args})
		if err != nil {
			return fmt.Errorf("%s: %v call failed: %w", t.ID, args["action"], err)
		}
		if res.IsError {
			return fmt.Errorf("%s: %v call failed: %s", t.ID, args["action"], resultText(res))
		}
		n := len(resultText(res))
		r := score(t.ID, t.Kind, base, n)
		rs = append(rs, r)
		rep.BaselineTotal += base
		rep.AnswerTotal += n
		if r.Smaller {
			rep.Wins++
		}
	}
	rep.Results = rs
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	if err := enc.Encode(rep); err != nil {
		return err
	}
	return verdict(rs, len(tf.Tasks), minWins)
}

// baseline is the bytes an agent reads without GraphLume for the task.
func baseline(project string, t task) (int, error) {
	n := 0
	if t.Kind == "review" {
		d, err := git(project, "diff", t.Base)
		if err != nil {
			return 0, err
		}
		n += len(d)
		names, err := git(project, "diff", "--name-only", t.Base)
		if err != nil {
			return 0, err
		}
		for _, f := range strings.Fields(names) {
			if strings.HasSuffix(f, ".go") && !strings.HasSuffix(f, "_test.go") {
				if b, err := os.ReadFile(filepath.Join(project, f)); err == nil { //nolint:gosec // G304: a file git diff lists in the checkout the operator names
					n += len(b)
				}
			}
		}
		return n, nil
	}
	out, _ := git(project, "grep", "-n", "-E", t.Grep) // exit 1 means no match
	n += len(out)
	for _, f := range t.Read {
		b, err := os.ReadFile(filepath.Join(project, f)) //nolint:gosec // G304: a file the committed task set names, in the checkout the operator names
		if err != nil {
			return 0, err
		}
		n += len(b)
	}
	return n, nil
}

func git(project string, args ...string) (string, error) {
	out, err := exec.Command("git", append([]string{"-C", project}, args...)...).Output() //nolint:gosec // G204: git with arguments from this tool and its committed task set
	return string(out), err
}

// resultText is the text an agent would receive from a tool result.
func resultText(res *sdk.CallToolResult) string {
	if res == nil {
		return ""
	}
	var b strings.Builder
	for _, c := range res.Content {
		if tc, ok := c.(*sdk.TextContent); ok {
			b.WriteString(tc.Text)
		}
	}
	return b.String()
}
