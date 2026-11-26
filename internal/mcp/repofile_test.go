package mcp

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// TestPathTakingToolsStayInsideTheRepository holds every tool that takes a
// file path from its caller to the same containment as skeleton: an absolute
// path outside the root, a "..", a Windows drive path and a symlink that leads
// out are all refused, and nothing outside the repository comes back.
func TestPathTakingToolsStayInsideTheRepository(t *testing.T) {
	root, outside := skeletonFixture(t)
	if runtime.GOOS != "windows" {
		if err := os.Symlink(filepath.Join(outside, "credentials"), filepath.Join(root, "pkg", "notes.go")); err != nil {
			t.Fatal(err)
		}
	}
	fs := newFullServer(t, nil, withRepoRoot(root))

	escapes := []string{
		filepath.Join(outside, "credentials"),
		"../outside/credentials",
		`C:\Windows\win.ini`,
	}
	if runtime.GOOS != "windows" {
		escapes = append(escapes, "pkg/notes.go")
	}
	for _, p := range escapes {
		for tool, args := range map[string]map[string]any{
			"outline":        {"path": p},
			"skeleton":       {"path": p},
			"verify_symbols": {"file_path": p, "proposed_content": "package p\n"},
		} {
			if tool == "verify_symbols" && p == "pkg/notes.go" {
				continue // nothing is read; a link inside the root is a name like any other
			}
			res := callTool(t, fs.sess, tool, args)
			text := resultText(res)
			if !res.IsError {
				t.Errorf("%s(%q) was accepted:\n%s", tool, p, text)
			}
			if strings.Contains(text, skeletonCanary) {
				t.Errorf("%s(%q) leaked content from outside the repository:\n%s", tool, p, text)
			}
		}
	}
}

// TestPathTakingToolsCapContent: content a caller sends for in-memory
// checking is held to index.max_file_bytes, like a file read from disk.
func TestPathTakingToolsCapContent(t *testing.T) {
	root, _ := skeletonFixture(t)
	fs := newFullServer(t, seedChain, withRepoRoot(root), func(d *Deps) { d.Config.MaxFileBytes = 1024 })
	huge := "package p\n" + strings.Repeat("// x\n", 1000)
	for tool, args := range map[string]map[string]any{
		"verify_symbols": {"file_path": "pkg/ok.go", "proposed_content": huge},
		"patch":          {"path": "pkg/ok.go", "content": huge},
	} {
		res := callTool(t, fs.sess, tool, args)
		if !res.IsError || !strings.Contains(resultText(res), "limit") {
			t.Errorf("%s accepted content over the size limit:\n%s", tool, resultText(res))
		}
	}
}

// TestEditToolsDoNotFollowASwappedSymlink: the editing tools read the file an
// indexed symbol lives in. If that file has since been replaced by a symlink
// to somewhere outside the repository, the read must refuse, or a dry run's
// diff preview would serve the outside file.
func TestEditToolsDoNotFollowASwappedSymlink(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlinks need privileges on Windows")
	}
	root, outside := skeletonFixture(t)
	secret := filepath.Join(outside, "swap.go")
	body := "package pkg\n\nfunc Swapped() int {\n\treturn 1 // " + skeletonCanary + "\n}\n"
	if err := os.WriteFile(secret, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(secret, filepath.Join(root, "pkg", "swap.go")); err != nil {
		t.Fatal(err)
	}
	seed := func(ctx context.Context, reg *registry.Registry, runID int64) {
		w, err := reg.NewWriter(ctx, runID)
		if err != nil {
			t.Fatal(err)
		}
		defer w.Close()
		f := model.File{Path: "pkg/swap.go", Language: "go", ContentHash: "h", ParseStatus: "ok"}
		id, _ := w.AddFile(ctx, &f)
		sym := model.Symbol{
			FileID: id, Kind: model.KindFunction, Name: "Swapped", FQN: "pkg.Swapped", Exported: true,
			Range:      model.Range{Start: model.Position{Line: 3}, End: model.Position{Line: 5}},
			Confidence: model.ConfidenceExact, Source: model.SourceCompiler,
		}
		if _, err := w.AddSymbol(ctx, &sym); err != nil {
			t.Fatal(err)
		}
		_ = w.Flush(ctx)
	}
	fs := newFullServer(t, seed, withRepoRoot(root))
	ctx := context.Background()
	type call func() (*sdk.CallToolResult, *Response, error)
	for tool, run := range map[string]call{
		"replace_body": func() (*sdk.CallToolResult, *Response, error) {
			return fs.srv.replaceSymbolBody(ctx, nil, replaceSymbolBodyArgs{Name: "Swapped", NewBody: "return 2", DryRun: true})
		},
		"insert_after": func() (*sdk.CallToolResult, *Response, error) {
			return fs.srv.insertAfterSymbol(ctx, nil, insertAfterSymbolArgs{Name: "Swapped", Code: "func X() {}", DryRun: true})
		},
		"safe_delete": func() (*sdk.CallToolResult, *Response, error) {
			return fs.srv.safeDeleteSymbol(ctx, nil, safeDeleteSymbolArgs{Name: "Swapped", Force: true, DryRun: true})
		},
	} {
		res, resp, err := run()
		if err != nil {
			t.Fatalf("%s: %v", tool, err)
		}
		text := ""
		if res != nil {
			text = resultText(res)
		}
		if resp != nil {
			for _, it := range resp.Items {
				text += it.Excerpt
			}
		}
		if strings.Contains(text, skeletonCanary) {
			t.Errorf("%s followed a symlink out of the repository:\n%s", tool, text)
		}
		if res == nil || !res.IsError {
			t.Errorf("%s accepted a file that resolves outside the repository:\n%s", tool, text)
		}
	}
}
