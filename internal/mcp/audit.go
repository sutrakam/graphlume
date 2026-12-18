package mcp

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// ---------------------------------------------------------------- audit log
//
// WHO ASKED THE INDEX WHAT, AND WHEN.
//
// An agent session reads the structure of a private codebase. A team that has
// to answer "what did the agent look at before it made this change?" needs a
// record that does not depend on the agent's own transcript, and a security
// review needs one before it will approve the tool at all.
//
// The log is opt-in and local: one JSON object per line, appended to a file
// the user names, never sent anywhere. It records the call, not the answer —
// the answer is repository content, and copying it into a second file would
// double the places private source can leak from.
//
// Nor does it record the arguments. A task description or a symbol name says
// what someone is working on, and a pasted task can carry a credential. An
// event keeps the arguments' shape (each top-level name, its JSON type and its
// size) and a salted hash of them, which is enough to see that an agent asked
// the same thing three times without being able to say what it asked. The salt
// is per user and persistent (LoadOrCreateAuditSalt), so the hashes of one
// user's logs compare across restarts and nobody else's do.
//
// Logs written before 1.0.1 kept the arguments themselves. They are still
// read (LegacyArguments), counted by SummarizeAudit so `graphlume stats` can
// say so, and removed by PurgeAuditArguments (`graphlume stats --purge-args`).

// AuditEvent is one tool call.
type AuditEvent struct {
	Time string `json:"time"` // RFC 3339, UTC
	// Session distinguishes concurrent agents on one server; identity.go has
	// the scheme. It is stdio-<pid>-<start> on stdio, "hdr-" and a salted hash
	// when the client sent X-GraphLume-Session, the transport's session id on
	// stateful HTTP, and UnknownSession on stateless HTTP without the header.
	// Empty where the transport has none.
	Session string `json:"session,omitempty"`
	// Client is the calling client's name@version, recorded on stateless
	// HTTP, where calls without a session are grouped by it. Absent when the
	// client did not say.
	Client string `json:"client,omitempty"`
	// Trace is the trace id of the call's W3C traceparent, when it sent one.
	// It correlates this one call with the client's own traces; it is not a
	// session, because many clients start a trace per request.
	Trace string `json:"trace,omitempty"`
	// Transport is how the call arrived: "mcp" for a protocol client, or the
	// name of an in-process front end ("rest", "cli", "portal").
	Transport string `json:"transport"`
	// TokenName is the NAME of the token that made the call, on a server
	// started with a tokens file: the label the operator gave the entry. The
	// token is never recorded and neither is its hash, because a log holding
	// either would be a second place to take a credential from.
	TokenName string `json:"token_name,omitempty"`
	// Repo is the repository this server answers for, so a log shared by
	// several servers says which one was asked: the id it is served under
	// (serve --all: the /r/<id> and `project` value), else the base name of
	// its root. The path is not recorded: it names the user's directories.
	Repo string `json:"repo,omitempty"`
	// RoutedTo is the served repository that answered, when the call named
	// another one with `project`. That repository records the call too, as
	// an in-process call; this line is the one with the caller's session,
	// token and network facts.
	RoutedTo string `json:"routed_to,omitempty"`
	// RemoteAddr is the peer address of an HTTP call, host only, as the HTTP
	// guard saw it. UserAgent is the User-Agent header, cut and made printable.
	// Both are the caller's network facts, not an identity.
	RemoteAddr string `json:"remote_addr,omitempty"`
	UserAgent  string `json:"user_agent,omitempty"`
	// Subject is the signed-in person behind the call. Nothing sets it until
	// single sign-on exists; the field is reserved so logs keep one shape.
	Subject string `json:"subject,omitempty"`
	// Tool is the tool called, when GraphLume declares it (auditvocab.go).
	// Any other name is written as auditUnknownTool and ToolHash, 8 hex
	// digits of its salted SHA-256: a client chooses the name, and a name can
	// carry a credential.
	Tool     string `json:"tool"`
	ToolHash string `json:"tool_hash,omitempty"`
	// ArgShape is the call's declared arguments without their values: each
	// top-level name, its JSON type and its size. Undeclared names are
	// counted under UnknownArgs and hashed into UnknownArgHash, never written.
	ArgShape       []AuditArg `json:"arg_shape,omitempty"`
	UnknownArgs    int        `json:"unknown_args,omitempty"`
	UnknownArgHash string     `json:"unknown_arg_hash,omitempty"`
	// ArgBytes is the size of the arguments as sent.
	ArgBytes   int64 `json:"arg_bytes,omitempty"`
	DurationMS int64 `json:"duration_ms"`
	// Outcome is "ok", "tool_error" (the tool answered with isError),
	// "protocol_error" (the call never reached a handler) or OutcomeNoIndex
	// (no tool ran: the project had no index yet).
	Outcome string `json:"outcome"`
	// ResultBytes is the size of the answer's text. StructuredBytes is the
	// size of the structured copy of the same answer. Both are sizes only:
	// the answer itself is never recorded.
	ResultBytes     int64 `json:"result_bytes"`
	StructuredBytes int64 `json:"structured_bytes,omitempty"`
	// CitedFiles and CitedFileBytes are how many indexed files this answer
	// named that no earlier answer in the same session had named, and their
	// total size when indexed. Numbers only; the paths are not recorded.
	// Summed over a session they are the size of the distinct files its
	// answers pointed at, which is an upper bound on reading those files whole
	// and not a saving. See usage.go.
	CitedFiles     int64 `json:"cited_files,omitempty"`
	CitedFileBytes int64 `json:"cited_file_bytes,omitempty"`
	// Empty is an answer with no rows. With the next event of the same
	// session it shows whether the agent believed it (see
	// SessionStats.SearchAfterEmpty).
	Empty bool `json:"empty,omitempty"`
	// ArgHash is an 8-hex-char prefix of the salted SHA-256 of the tool and
	// its canonical arguments: equal for the same call, whatever the key
	// order, and meaningless without the salt. Used to spot repeated calls.
	ArgHash string `json:"arg_hash,omitempty"`

	// LegacyArguments and LegacyArgsCut are read from logs written before
	// 1.0.1, which kept the arguments as sent. They are never written: Record
	// clears both.
	LegacyArguments json.RawMessage `json:"arguments,omitempty"`
	LegacyArgsCut   bool            `json:"arguments_truncated,omitempty"`

	// rawArgs are the arguments as sent, held only until Record has hashed
	// and shaped them. Unexported, so never marshalled.
	rawArgs json.RawMessage
	// sessionHeader is X-GraphLume-Session as sent, held only until Record
	// has replaced it with its salted hash in Session. Unexported, so never
	// marshalled: the value is the client's and may name a CI job or a person.
	sessionHeader string
}

// WithArguments returns the event carrying a call's arguments as sent, so
// Record can keep their shape and hash and nothing else. For a front end that
// records its own calls (the portal hub); the server records the rest.
func (e AuditEvent) WithArguments(args json.RawMessage) AuditEvent {
	e.rawArgs = args
	return e
}

// AuditArg is one top-level argument of a call, without its value.
type AuditArg struct {
	Name  string `json:"name"`
	Type  string `json:"type"` // string, number, boolean, object, array or null
	Bytes int64  `json:"bytes"`
}

// maxAuditArgs bounds the argument names kept per event. A registered tool
// takes a handful; more is a client inventing names, and the log must not grow
// with them.
const maxAuditArgs = 32

// auditToolBytes bounds the tool name auditEvent passes on. A declared name is
// a few words; a longer one is hashed by Record and never written.
const auditToolBytes = 128

// auditUnknownTool is what an event records for a tool GraphLume does not
// declare.
const auditUnknownTool = "(unknown)"

// auditMoreArgs marks an ArgShape cut at maxAuditArgs.
const auditMoreArgs = "(more)"

// AuditLog appends events to a writer, one JSON line each.
//
// Safe for concurrent use: an HTTP server answers several sessions at once and
// interleaved partial lines would make the file unparseable.
type AuditLog struct {
	mu    sync.Mutex
	w     io.Writer
	salt  []byte
	vocab auditVocabulary
}

// NewAuditLog returns a log writing to w. The caller owns w and closes it.
func NewAuditLog(w io.Writer) *AuditLog {
	salt := make([]byte, 32)
	_, _ = rand.Read(salt)
	return &AuditLog{w: w, salt: salt, vocab: declaredVocabulary()}
}

// SetSalt sets a persistent 32-byte salt for ArgHash computation.
func (a *AuditLog) SetSalt(salt []byte) {
	if a == nil || len(salt) == 0 {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.salt = append([]byte(nil), salt...)
}

// auditSaltFile is the salt's file name in the user's GraphLume directory.
const auditSaltFile = "audit.salt"

// LoadOrCreateAuditSalt returns the 32-byte salt kept in dir/audit.salt,
// creating it (mode 0600, in a 0700 directory) the first time. Two servers
// starting at once agree on one salt: the salt is written to a private
// temporary file and published by a hard link, which fails if the name
// exists, so the loser reads the winner's and no reader ever sees a half
// written salt from this code. A short file (an older writer still filling it,
// or damage) is waited on for a bounded time rather than failed at once.
//
// The salt is the user's, not the repository's: it sits in the user's
// configuration directory, never in a checkout that may be shared or
// committed.
func LoadOrCreateAuditSalt(dir string) ([]byte, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("create %s: %w", dir, err)
	}
	p := filepath.Join(dir, auditSaltFile)
	deadline := time.Now().Add(auditSaltWait)
	for {
		salt, err := readAuditSalt(p)
		if err == nil {
			return salt, nil
		}
		if !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
		if !errors.Is(err, errSaltShort) {
			created, cerr := createAuditSalt(dir, p)
			if cerr != nil {
				return nil, cerr
			}
			if created != nil {
				return created, nil
			}
			continue // another process published first; read theirs
		}
		if time.Now().After(deadline) {
			return nil, errors.New("the audit salt file stays incomplete; is another process rewriting it?")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// auditSaltWait bounds how long a short salt file is waited on.
const auditSaltWait = 2 * time.Second

// errSaltShort marks a salt file that exists but is not yet 32 bytes.
var errSaltShort = errors.New("audit salt incomplete")

// createAuditSalt writes a fresh salt to a temporary file in dir and links it
// to p. It returns nil, nil when p already exists.
func createAuditSalt(dir, p string) ([]byte, error) {
	salt := make([]byte, 32)
	if _, err := rand.Read(salt); err != nil {
		return nil, err
	}
	f, err := os.CreateTemp(dir, auditSaltFile+".*.tmp")
	if err != nil {
		return nil, fmt.Errorf("create the audit salt: %w", err)
	}
	tmp := f.Name()
	defer func() { _ = os.Remove(tmp) }()
	_, werr := f.Write(salt)
	serr := f.Sync()
	cerr := f.Close()
	if err := errors.Join(werr, serr, cerr, os.Chmod(tmp, 0o600)); err != nil {
		return nil, fmt.Errorf("write the audit salt: %w", err)
	}
	if err := linkAuditSalt(tmp, p); err != nil {
		if errors.Is(err, os.ErrExist) {
			return nil, nil
		}
		// A filesystem without hard links (some FUSE, SMB and exFAT
		// mounts) refuses the link with ENOTSUP or EPERM. Publish by an
		// exclusive create instead: a reader may then see the file short
		// for a moment, which readAuditSalt waits out (errSaltShort).
		return publishAuditSaltExcl(p, salt, err)
	}
	return salt, nil
}

// linkAuditSalt is os.Link; a test replaces it to stand for a filesystem
// without hard links.
var linkAuditSalt = os.Link

// publishAuditSaltExcl writes salt to p with O_EXCL, the publication used
// where hard links are not supported. linkErr is why the link was refused.
func publishAuditSaltExcl(p string, salt []byte, linkErr error) ([]byte, error) {
	f, err := os.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600) //nolint:gosec // G304: a fixed name in the user's config directory
	if err != nil {
		if errors.Is(err, os.ErrExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("publish the audit salt: %w", errors.Join(linkErr, err))
	}
	_, werr := f.Write(salt)
	serr := f.Sync()
	cerr := f.Close()
	if err := errors.Join(werr, serr, cerr); err != nil {
		return nil, fmt.Errorf("write the audit salt: %w", err)
	}
	return salt, nil
}

// readAuditSalt reads a salt file, refusing one that is not a regular file of
// at least 32 bytes, and tightening one that others can read.
func readAuditSalt(p string) ([]byte, error) {
	fi, err := os.Lstat(p)
	if err != nil {
		return nil, err
	}
	if !fi.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a regular file", p)
	}
	b, err := os.ReadFile(p) //nolint:gosec // G304: a fixed name in the user's config directory
	if err != nil {
		return nil, err
	}
	if len(b) < 32 {
		// Being written by the process that created it, or damaged. Either
		// way not a salt yet; the caller retries.
		return nil, fmt.Errorf("%s holds %d bytes, want 32: %w: %w", p, len(b), errSaltShort, os.ErrNotExist)
	}
	if fi.Mode().Perm()&0o077 != 0 {
		_ = os.Chmod(p, 0o600)
	}
	return b[:32], nil
}

// ComputeArgHash returns an 8-hex-char salted SHA-256 prefix of tool and args.
// The arguments are canonicalised first (keys sorted, insignificant space
// dropped), so the same call hashes the same however the client spelled it.
func ComputeArgHash(salt []byte, tool string, args json.RawMessage) string {
	h := sha256.New()
	h.Write(salt)
	h.Write([]byte(tool))
	h.Write([]byte{0})
	if len(args) > 0 {
		h.Write(canonicalArgs(args))
	}
	sum := h.Sum(nil)
	return hex.EncodeToString(sum[:4])
}

// headerSessionKey is the session written for an X-GraphLume-Session value:
// "hdr-" and 16 hex characters of its salted SHA-256. Equal for equal values
// in one user's logs, and meaningless without the salt, like ArgHash.
func headerSessionKey(salt []byte, value string) string {
	h := sha256.New()
	h.Write(salt)
	h.Write([]byte(SessionHeader))
	h.Write([]byte{0})
	h.Write([]byte(value))
	sum := h.Sum(nil)
	return "hdr-" + hex.EncodeToString(sum[:8])
}

// canonicalArgs re-encodes JSON with sorted keys. Numbers keep their text.
// Anything that is not JSON is hashed as sent.
func canonicalArgs(args json.RawMessage) []byte {
	dec := json.NewDecoder(bytes.NewReader(args))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return args
	}
	b, err := json.Marshal(v)
	if err != nil {
		return args
	}
	return b
}

// argShape is args without their values: each top-level name that declared
// lists, its JSON type and its size. A name GraphLume does not declare is
// returned under unknown, never written into the shape. Only a JSON object has
// names; any other value is recorded as one unnamed entry of its type.
func argShape(args json.RawMessage, declared map[string]struct{}) (shape []AuditArg, unknown []string) {
	trimmed := bytes.TrimSpace(args)
	if len(trimmed) == 0 {
		return nil, nil
	}
	var fields map[string]json.RawMessage
	if trimmed[0] != '{' || json.Unmarshal(trimmed, &fields) != nil {
		return []AuditArg{{Name: "", Type: jsonType(trimmed), Bytes: int64(len(trimmed))}}, nil
	}
	names := make([]string, 0, len(fields))
	for n := range fields {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		if _, ok := declared[n]; !ok {
			unknown = append(unknown, n)
			continue
		}
		if len(shape) == maxAuditArgs {
			continue
		}
		v := bytes.TrimSpace(fields[n])
		shape = append(shape, AuditArg{Name: n, Type: jsonType(v), Bytes: int64(len(v))})
	}
	if len(names)-len(unknown) > maxAuditArgs {
		shape = append(shape, AuditArg{Name: auditMoreArgs})
	}
	return shape, unknown
}

func jsonType(v []byte) string {
	if len(v) == 0 {
		return "invalid"
	}
	switch v[0] {
	case '"':
		return "string"
	case '{':
		return "object"
	case '[':
		return "array"
	case 't', 'f':
		return "boolean"
	case 'n':
		return "null"
	}
	if v[0] == '-' || (v[0] >= '0' && v[0] <= '9') {
		return "number"
	}
	return "invalid"
}

// ConfigChangeEvent is the record of a running server taking in a changed
// piece of its configuration (a tokens file, a policy, the edit permission).
// It carries the SHA-256 of the old and the new content, never the content: a
// tokens file holds credentials' hashes and a policy names paths, and neither
// belongs in a second file.
type ConfigChangeEvent struct {
	Time string `json:"time"`
	// Event is always ConfigChangeKind; it tells the line from a tool call.
	Event string `json:"event"`
	// What names the configuration: "tokens_file", "policy" or "allow_edits".
	What string `json:"what"`
	// OldSHA256 is empty when there was nothing before.
	OldSHA256 string `json:"old_sha256,omitempty"`
	NewSHA256 string `json:"new_sha256"`
}

// ConfigChangeKind is the Event value of a configuration change line.
const ConfigChangeKind = "config_change"

// RecordConfigChange writes one config_change line. Like Record it drops a
// write failure. Summaries skip the line: it has no tool or outcome.
func (a *AuditLog) RecordConfigChange(what, oldSHA, newSHA string) {
	if a == nil || a.w == nil {
		return
	}
	line, err := json.Marshal(ConfigChangeEvent{
		Time: time.Now().UTC().Format(time.RFC3339), Event: ConfigChangeKind,
		What: what, OldSHA256: oldSHA, NewSHA256: newSHA,
	})
	if err != nil {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	_, _ = a.w.Write(append(line, '\n'))
}

// Record writes one event. A write failure is dropped: refusing to answer an
// agent because a log disk is full would turn an observability feature into an
// outage, and the caller has no better place to report it.
func (a *AuditLog) Record(ev AuditEvent) {
	if a == nil || a.w == nil {
		return
	}
	raw, sent := ev.rawArgs, ev.Tool
	ev.rawArgs, ev.LegacyArguments, ev.LegacyArgsCut = nil, nil, false
	ev.ArgShape, ev.UnknownArgs, ev.UnknownArgHash, ev.ToolHash = nil, 0, "", ""
	header := ev.sessionHeader
	ev.sessionHeader = ""

	a.mu.Lock()
	defer a.mu.Unlock()
	declared, known := a.vocab[sent]
	if !known {
		ev.Tool, ev.ToolHash = auditUnknownTool, auditNameHash(a.salt, "tool", sent)
	}
	if len(raw) > 0 {
		var unknown []string
		ev.ArgShape, unknown = argShape(raw, declared)
		ev.ArgBytes = int64(len(raw))
		if len(unknown) > 0 {
			ev.UnknownArgs, ev.UnknownArgHash = len(unknown), auditNameHash(a.salt, "args", unknown...)
		}
	}
	if ev.ArgHash == "" && len(a.salt) > 0 {
		ev.ArgHash = ComputeArgHash(a.salt, sent, raw)
	}
	if header != "" {
		ev.Session = headerSessionKey(a.salt, header)
	}
	line, err := json.Marshal(ev)
	if err != nil {
		return
	}
	_, _ = a.w.Write(append(line, '\n'))
}

// repoName is the repository this server answers for, in audit lines and
// metrics: the id it is served under, else the base name of its root, else
// empty.
func (s *Server) repoName() string {
	if s.deps.RepoID != "" {
		return s.deps.RepoID
	}
	if s.deps.Config.RepoRoot == "" {
		return ""
	}
	return filepath.Base(s.deps.Config.RepoRoot)
}

// auditEvent builds the record of one measured call. The measuring is done
// once, in usageMiddleware, and shared with the session counters.
func (s *Server) auditEvent(call *sdk.CallToolRequest, m callMeasure, scratch *callScratch) AuditEvent {
	ev := AuditEvent{
		Time:            m.started.UTC().Format(time.RFC3339),
		Transport:       s.transportOf(call),
		TokenName:       s.tokenNameOf(call),
		Tool:            clip(m.tool, auditToolBytes),
		DurationMS:      m.elapsed.Milliseconds(),
		Outcome:         m.outcome,
		Empty:           m.empty,
		ResultBytes:     m.resultBytes,
		StructuredBytes: m.structuredBytes,
	}
	if scratch != nil {
		ev.CitedFiles, ev.CitedFileBytes = scratch.citedFiles, scratch.citedFileBytes
	}
	ev.Repo = s.repoName()
	ev.RemoteAddr, ev.UserAgent = remoteFacts(call)
	id := s.identify(call)
	ev.Session, ev.Client, ev.Trace, ev.sessionHeader = id.session, id.client, id.trace, id.header
	ev.rawArgs = call.Params.Arguments
	return ev
}

// recordUnknownTool records a call from an in-process front end that named no
// tool this server has.
//
// Over the protocol such a call reaches the middleware above and is recorded
// as a protocol_error. A front end answers it before the protocol is involved
// (Invoker.Call), which would leave no trace: the one kind of call missing
// from the log would be the one that asked for something the caller may not have.
// On a shared server that is a token probing outside its scope, which is
// exactly what the log is read for.
func (s *Server) recordUnknownTool(ss *sdk.ServerSession, name string, args json.RawMessage) {
	log := s.deps.Audit
	if log == nil {
		return
	}
	ev := AuditEvent{
		Time:      s.now().UTC().Format(time.RFC3339),
		Transport: "mcp",
		Tool:      clip(name, auditToolBytes),
		Outcome:   "protocol_error",
	}
	if fe, ok := s.frontEnds.Load(ss); ok {
		if f, ok := fe.(frontEndInfo); ok {
			ev.Transport, ev.TokenName = f.name, f.tokenName
		}
	}
	ev.rawArgs = args
	log.Record(ev)
}

// OutcomeNoIndex is the outcome of a call that no tool ran for, because the
// project had no index when it was made: the caller was told what to run.
const OutcomeNoIndex = "no_index"

// UnansweredEvent is the audit record of a call that was answered without
// running a tool (outcome says why, e.g. OutcomeNoIndex), with res as what
// was sent. It names the session, client and arguments as the record of a
// call a tool answered does, so a server that starts answering from an index
// later carries on the same lines. The caller records it (AuditLog.Record),
// at once or when a log exists to record it in.
func (s *Server) UnansweredEvent(call *sdk.CallToolRequest, started time.Time, elapsed time.Duration, outcome string, res *sdk.CallToolResult) AuditEvent {
	m := callMeasure{tool: call.Params.Name, outcome: outcome, elapsed: elapsed, started: started}
	if res != nil {
		for _, c := range res.Content {
			if t, ok := c.(*sdk.TextContent); ok {
				m.resultBytes += int64(len(t.Text))
			}
		}
		if !(s.textOnly() && wireTransport(s.transportOf(call))) {
			m.structuredBytes = structuredSize(res.StructuredContent)
		}
	}
	return s.auditEvent(call, m, nil)
}

// transportOf names the front end a call arrived through.
func (s *Server) transportOf(call *sdk.CallToolRequest) string {
	if call != nil && call.Session != nil {
		if fe, ok := s.frontEnds.Load(call.Session); ok {
			if f, ok := fe.(frontEndInfo); ok {
				return f.name
			}
		}
	}
	return "mcp"
}

// tokenNameOf names the token behind a call, or "" on a server with no named
// tokens.
//
// Both sources are set by this process and neither by the caller. An
// in-process session carries the name it was opened with (NewInvokerAs). A
// call over HTTP carries the identity the HTTP guard attached after checking
// the bearer token; it is not a field of the request a client sends, and over
// stdio there is none.
func (s *Server) tokenNameOf(call *sdk.CallToolRequest) string {
	if call == nil {
		return ""
	}
	if call.Session != nil {
		if fe, ok := s.frontEnds.Load(call.Session); ok {
			if f, ok := fe.(frontEndInfo); ok {
				return f.tokenName
			}
			return ""
		}
	}
	if call.Extra != nil && call.Extra.TokenInfo != nil {
		return call.Extra.TokenInfo.UserID
	}
	return ""
}

// auditRemoteAddrKey is the TokenInfo.Extra key under which the HTTP guard
// passes the peer address of the request.
const auditRemoteAddrKey = "remote_addr"

// auditUserAgentBytes bounds the recorded User-Agent.
const auditUserAgentBytes = 128

// remoteFacts reads the peer address and User-Agent of an HTTP call. Both are
// empty for a call that did not arrive over HTTP.
func remoteFacts(call *sdk.CallToolRequest) (addr, agent string) {
	if call == nil || call.Extra == nil {
		return "", ""
	}
	if ti := call.Extra.TokenInfo; ti != nil {
		if v, ok := ti.Extra[auditRemoteAddrKey].(string); ok {
			addr = clip(printable(v), 64)
		}
	}
	if call.Extra.Header != nil {
		agent = clip(printable(call.Extra.Header.Get("User-Agent")), auditUserAgentBytes)
	}
	return addr, agent
}

// printable drops control characters, so a header cannot forge a log line.
func printable(s string) string {
	return strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, s)
}
