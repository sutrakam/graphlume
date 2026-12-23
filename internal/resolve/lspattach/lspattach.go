// Package lspattach asks a language server the user already runs for the
// definitions of call sites the index could not resolve. The user gives a
// socket path or a loopback port; GraphLume only connects to it and never
// starts a server. Answers carry the high tier and the label "lsp".
package lspattach

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/sutrakam/graphlume/pkg/model"
)

// Label marks every resolution this package produces.
const Label = "lsp"

// Site is an unresolved reference: a file and the 0-based line and column of
// the identifier.
type Site struct {
	Path      string
	Line, Col int
}

// Target is where the server says a site is defined (1-based line and column).
type Target struct {
	Path      string
	Line, Col int
}

// Resolution is one definition found for a site.
type Resolution struct {
	Site       Site
	Target     Target
	Confidence model.Confidence
	Label      string
}

// Client talks to an already running language server.
type Client struct {
	mu   sync.Mutex
	conn net.Conn
	r    *bufio.Reader
	id   int
}

// Attach connects to the server at addr (a unix socket path, a port number,
// or a loopback host:port) and performs the initialize handshake for root.
func Attach(ctx context.Context, addr, root string) (*Client, error) {
	network, address, err := parseAddr(addr)
	if err != nil {
		return nil, err
	}
	conn, err := dial(ctx, network, address)
	if err != nil {
		return nil, fmt.Errorf("lsp server not reachable at %s: %w", addr, err)
	}
	c := &Client{conn: conn, r: bufio.NewReader(conn)}
	params := map[string]any{"processId": nil, "rootUri": fileURI(root), "capabilities": map[string]any{}}
	if _, err := c.call(ctx, "initialize", params); err != nil {
		_ = conn.Close()
		return nil, err
	}
	if err := c.send(map[string]any{"jsonrpc": "2.0", "method": "initialized", "params": map[string]any{}}); err != nil {
		_ = conn.Close()
		return nil, err
	}
	return c, nil
}

func parseAddr(addr string) (network, address string, err error) {
	switch {
	case addr == "":
		return "", "", errors.New("lsp address is empty")
	case strings.ContainsRune(addr, filepath.Separator):
		return "unix", addr, nil
	}
	if _, perr := strconv.Atoi(addr); perr == nil {
		return "tcp", "127.0.0.1:" + addr, nil
	}
	host, _, serr := net.SplitHostPort(addr)
	if serr != nil {
		return "", "", fmt.Errorf("lsp address %q is not a socket path, a port or host:port", addr)
	}
	if ip := net.ParseIP(host); host != "localhost" && (ip == nil || !ip.IsLoopback()) {
		return "", "", fmt.Errorf("lsp address %q is not on this machine", addr)
	}
	return "tcp", addr, nil
}

// Close says goodbye and drops the connection.
func (c *Client) Close() error {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	_, _ = c.call(ctx, "shutdown", nil)
	_ = c.send(map[string]any{"jsonrpc": "2.0", "method": "exit"})
	return c.conn.Close()
}

// Resolve asks for the definitions of each site. A site the server cannot
// answer is skipped; a broken connection is an error.
func (c *Client) Resolve(ctx context.Context, sites []Site) ([]Resolution, error) {
	var out []Resolution
	for _, s := range sites {
		params := map[string]any{
			"textDocument": map[string]string{"uri": fileURI(s.Path)},
			"position":     map[string]int{"line": s.Line, "character": s.Col},
		}
		raw, err := c.call(ctx, "textDocument/definition", params)
		if err != nil {
			return out, err
		}
		for _, loc := range decodeLocations(raw) {
			p, ok := uriPath(loc.URI)
			if !ok {
				continue
			}
			out = append(out, Resolution{Site: s, Confidence: model.ConfidenceHigh, Label: Label,
				Target: Target{Path: p, Line: loc.Range.Start.Line + 1, Col: loc.Range.Start.Character + 1}})
		}
	}
	return out, nil
}

type location struct {
	URI   string `json:"uri"`
	Range struct {
		Start struct{ Line, Character int } `json:"start"`
	} `json:"range"`
}

// decodeLocations accepts a Location, a list of them, or null.
func decodeLocations(raw json.RawMessage) []location {
	var many []location
	if json.Unmarshal(raw, &many) == nil {
		return many
	}
	var one location
	if json.Unmarshal(raw, &one) == nil && one.URI != "" {
		return []location{one}
	}
	return nil
}

func fileURI(p string) string { return (&url.URL{Scheme: "file", Path: filepath.ToSlash(p)}).String() }

func uriPath(s string) (string, bool) {
	u, err := url.Parse(s)
	if err != nil || u.Scheme != "file" {
		return "", false
	}
	return filepath.FromSlash(u.Path), true
}

func (c *Client) send(msg any) error {
	b, err := json.Marshal(msg)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(c.conn, "Content-Length: %d\r\n\r\n%s", len(b), b)
	return err
}

func (c *Client) call(ctx context.Context, method string, params any) (json.RawMessage, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if dl, ok := ctx.Deadline(); ok {
		_ = c.conn.SetDeadline(dl)
	}
	c.id++
	id := c.id
	if err := c.send(map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params}); err != nil {
		return nil, err
	}
	for {
		body, err := c.read()
		if err != nil {
			return nil, err
		}
		var resp struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Result json.RawMessage `json:"result"`
			Error  *struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		if json.Unmarshal(body, &resp) != nil {
			continue
		}
		if resp.Method != "" && len(resp.ID) > 0 && string(resp.ID) != "null" {
			var result json.RawMessage = []byte("null")
			if resp.Method == "workspace/configuration" {
				result = []byte("[]")
			}
			reply := map[string]any{
				"jsonrpc": "2.0",
				"id":      resp.ID,
				"result":  result,
			}
			go func() { _ = c.send(reply) }()
			continue
		}
		var respID int
		if len(resp.ID) == 0 || json.Unmarshal(resp.ID, &respID) != nil || respID != id {
			continue
		}
		if resp.Error != nil {
			return nil, fmt.Errorf("lsp %s: %s", method, resp.Error.Message)
		}
		return resp.Result, nil
	}
}

func (c *Client) read() ([]byte, error) {
	n := -1
	for {
		line, err := c.r.ReadString('\n')
		if err != nil {
			return nil, err
		}
		line = strings.TrimSpace(line)
		if line == "" {
			break
		}
		if v, ok := strings.CutPrefix(line, "Content-Length: "); ok {
			n, _ = strconv.Atoi(v)
		}
	}
	if n < 0 || n > 16<<20 {
		return nil, errors.New("lsp: bad message length")
	}
	body := make([]byte, n)
	_, err := io.ReadFull(c.r, body)
	return body, err
}
