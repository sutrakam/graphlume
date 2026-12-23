// mcp-latency measures what an agent waits for: the warm MCP round trip per
// tool (request written to response read, over stdio, to one long-lived
// `graphlume serve`), and next to it the cold CLI (a new process per answer).
//
//	go run ./scripts/bench/mcp-latency -bin ./graphlume -project /path/to/repo \
//	    -queries scripts/bench/mcp-latency/queries-graphlume.json -n 500 > latency.json
//
// The project must already be indexed. Nothing is written to it: serve runs
// with --profile full and no audit log. No threshold is checked here, in line
// with the repository's no-gate rule for measurements.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

type queries struct {
	MCP []struct {
		Tool string         `json:"tool"`
		Args map[string]any `json:"args"`
	} `json:"mcp"`
	CLI [][]string `json:"cli"`
}

func main() {
	bin := flag.String("bin", "graphlume", "graphlume binary")
	project := flag.String("project", ".", "indexed repository")
	qfile := flag.String("queries", "scripts/bench/mcp-latency/queries-graphlume.json", "query mix")
	n := flag.Int("n", 200, "measured calls per tool")
	warm := flag.Int("warmup", 20, "unmeasured calls per tool first")
	cold := flag.Int("cold", 10, "runs per cold CLI command")
	flag.Parse()
	if err := run(*bin, *project, *qfile, *n, *warm, *cold); err != nil {
		fmt.Fprintln(os.Stderr, "mcp-latency:", err)
		os.Exit(1)
	}
}

func run(bin, project, qfile string, n, warm, cold int) error {
	raw, err := os.ReadFile(qfile) //nolint:gosec // a path the operator names
	if err != nil {
		return err
	}
	var q queries
	if err := json.Unmarshal(raw, &q); err != nil {
		return fmt.Errorf("%s: %w", qfile, err)
	}
	ver, _ := exec.Command(bin, "--version").Output() //nolint:gosec
	rep := Report{Build: strings.TrimSpace(string(ver)), Project: project, Profile: "full", Warmup: warm, Calls: n,
		Date:    time.Now().UTC().Format(time.RFC3339),
		Machine: Machine{OS: runtime.GOOS, Arch: runtime.GOARCH, CPUs: runtime.NumCPU(), LoadAvg: loadAvg()}}

	ctx := context.Background()
	cmd := exec.Command(bin, "--project", project, "serve", "--profile", "full") //nolint:gosec
	cmd.Env = append(os.Environ(), "GRAPHLUME_AUDIT_LOG=")
	sess, err := sdk.NewClient(&sdk.Implementation{Name: "mcp-latency", Version: "1"}, nil).
		Connect(ctx, &sdk.CommandTransport{Command: cmd}, nil)
	if err != nil {
		return fmt.Errorf("start serve: %w", err)
	}
	defer func() { _ = sess.Close() }()

	for _, c := range q.MCP {
		tl := ToolLatency{Tool: c.Tool}
		var ds []time.Duration
		for i := 0; i < warm+n; i++ {
			start := time.Now()
			res, err := sess.CallTool(ctx, &sdk.CallToolParams{Name: c.Tool, Arguments: c.Args})
			d := time.Since(start)
			if err != nil || res.IsError {
				tl.Errors++
				continue
			}
			if i >= warm {
				ds = append(ds, d)
			}
		}
		tl.Latency = percentiles(ds)
		rep.Tools = append(rep.Tools, tl)
	}
	for _, args := range q.CLI {
		cr := ColdRun{Args: args}
		var ds []time.Duration
		for i := 0; i < cold; i++ {
			c := exec.Command(bin, append([]string{"--project", project}, args...)...) //nolint:gosec
			start := time.Now()
			if err := c.Run(); err != nil {
				cr.Errors++
				continue
			}
			ds = append(ds, time.Since(start))
		}
		cr.Latency = percentiles(ds)
		rep.ColdCLI = append(rep.ColdCLI, cr)
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(rep)
}

// loadAvg is the 1/5/15-minute load, where the platform reports one.
func loadAvg() string {
	out, err := exec.Command("uptime").Output()
	if err != nil {
		return ""
	}
	s := string(out)
	if i := strings.Index(s, "load average"); i >= 0 {
		return strings.TrimSpace(s[i:])
	}
	return ""
}
