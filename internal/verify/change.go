package verify

import (
	"context"

	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// The diff checks: what the change itself did, read from both sides of each
// changed file rather than from a contract.
//
// The contract-based questions above can only judge a change against what a
// contract said. These four judge it against the code and the index, so they
// run with no contract at all:
//
//	A  broken_callers   a definition's signature changed or it was removed,
//	                    and a caller in a file the change left alone still
//	                    calls it. A caller proven at `exact` is a fact;
//	                    `high` and below are leads.
//	B  test_reach       a changed definition no test reaches, and an edited
//	                    test that reaches none of the changed definitions.
//	C  data_and_config  a table the change newly WRITES, and a configuration
//	                    key NAME it newly declares or reads. Never a value.
//	D  policy_and_sensitive_files
//	                    a declared policy rule broken in a changed file, and
//	                    a changed path that holds credential material.
//
// Scope drift against a contract (E) is the existing scope question.
//
// As with everything else here, this package reads no git and no disk: the
// caller hands over both sides of every file, and the parser and the index
// through ports.

// ChangeStatus is what happened to one file.
type ChangeStatus string

const (
	ChangeAdded    ChangeStatus = "added"
	ChangeModified ChangeStatus = "modified"
	ChangeDeleted  ChangeStatus = "deleted"
	ChangeRenamed  ChangeStatus = "renamed"
)

// FileChange is one changed file with its content before and after.
type FileChange struct {
	// Path is the file's path after the change; for a deletion, the path
	// that was removed.
	Path string
	// OldPath is the path before the change when it differs (a rename).
	OldPath string
	Status  ChangeStatus

	// Before is the content at the base the change is measured from, and
	// BeforeRead says it was read. An added file has no before side. A side
	// that could not be read is unknown, never empty: nothing is concluded
	// from it.
	Before     []byte
	BeforeRead bool
	// After is the content now, and AfterRead says it was read. A deleted
	// file has no after side.
	After     []byte
	AfterRead bool
}

// beforePath is where the file was before the change.
func (f FileChange) beforePath() string {
	if f.OldPath != "" {
		return f.OldPath
	}
	return f.Path
}

// SourceReader reads one version of one file into the facts the diff checks
// compare. Satisfied in production by the parser plus internal/analyze.
type SourceReader interface {
	Read(ctx context.Context, path string, src []byte) (SourceFacts, error)
}

// SourceFacts is what one version of one file defines, writes and reads.
type SourceFacts struct {
	// Parsed says a parser that extracts definitions read the file. False:
	// no definitions can be compared, which is unknown rather than "none".
	Parsed      bool
	Definitions []Definition
	// TableWrites are statements that write a table, attributed to the
	// definition that holds them.
	TableWrites []TableWrite
	// ConfigKeys are the configuration key names the file declares or reads.
	// Names only: nothing on this path ever holds a value.
	ConfigKeys []ConfigKey
}

// Definition is one definition in one version of a file.
type Definition struct {
	Name string
	Kind string
	Line int
	// Params is the declared parameter count, where the parser read one.
	Params model.Arity
	// Declaration is the declaration as written (dryrun.DeclarationSignature).
	Declaration string
	// Body is the definition's text. Compared between versions to tell a
	// changed definition from an unchanged one; never reported.
	Body string
	// Test marks test code.
	Test bool
	// References are the names the definition calls, as written.
	References []string
}

// TableWrite is one statement that writes a table.
type TableWrite struct {
	Table string
	// Symbol is the definition holding the statement, "" at file level.
	Symbol string
	Line   int
	// Certain is the recogniser's own certainty about the statement.
	Certain bool
}

// ConfigKey is one configuration key name a file declares or reads.
type ConfigKey struct {
	Name string
	Line int
}

// IndexGraph answers the questions the diff checks ask of the index.
//
// Each is asked of a definition by file and name, as the index holds it.
// Found false means the index holds no such definition (new, renamed,
// excluded, or the index is older than it): its callers and tests are then
// unresolved, never "none".
type IndexGraph interface {
	Callers(ctx context.Context, path, name string, floor model.Confidence) (CallerSet, error)
	Tests(ctx context.Context, path, name string) (TestSet, error)
	// Upstream is the names of the definitions that reach this one through
	// calls at or above floor, directly or not: what an edited test may call
	// to reach it.
	Upstream(ctx context.Context, path, name string, floor model.Confidence) ([]string, error)
}

// CallerSet is a definition's callers at or above a confidence floor.
type CallerSet struct {
	Found   bool
	Callers []Caller
	// BelowFloor counts the callers the floor left out.
	BelowFloor int
	// Truncated says the lookup was capped.
	Truncated bool
}

// Caller is one call into a definition.
type Caller struct {
	// Name and Path are the calling definition.
	Name string
	Path string
	// Line is the call site's line.
	Line       int
	Confidence model.Confidence
}

// TestSet is the tests the index finds covering a definition.
type TestSet struct {
	Found bool
	Tests []CoveringTest
}

// CoveringTest is one test and the signal that found it.
type CoveringTest struct {
	Name       string
	Path       string
	Signal     string
	Confidence model.Confidence
}

// PolicySource evaluates the repository's declared policy rules.
type PolicySource interface {
	Check(ctx context.Context) (PolicyReport, error)
}

// PolicyReport is one policy evaluation.
type PolicyReport struct {
	// Evaluated names the rule types that ran.
	Evaluated  []string
	Violations []PolicyViolation
	// NotEvaluated states each declared rule that could not run here, and why.
	NotEvaluated []string
}

// PolicyViolation is one broken policy rule.
type PolicyViolation struct {
	RuleID string
	// Severity is the policy's own: "error" fails `policy check`,
	// "warning" never does.
	Severity   string
	Message    string
	Path       string
	Line       int
	Confidence model.Confidence
}

// WithChanges supplies both sides of every changed file and the reader that
// turns them into definitions, table writes and configuration keys. Without
// it checks A, B and C are not asked, and the report says so.
func WithChanges(changes []FileChange, reader SourceReader) Option {
	return func(v *Verifier) {
		v.changes = changes
		v.reader = reader
	}
}

// WithIndexGraph supplies the index's callers and tests. Without it the
// callers of a changed signature (A) and the tests that reach a change (B)
// are not looked up.
func WithIndexGraph(g IndexGraph) Option {
	return func(v *Verifier) { v.graph = g }
}

// WithPolicy supplies the declared policy rules (D).
func WithPolicy(p PolicySource) Option {
	return func(v *Verifier) { v.policy = p }
}
