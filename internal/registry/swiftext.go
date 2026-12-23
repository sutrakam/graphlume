package registry

import (
	"context"
	"fmt"
	"strings"

	"github.com/sutrakam/graphlume/pkg/model"
)

// SwiftExtensionDecl reports whether a Swift type record's signature is an
// extension (`extension Data`, `public extension Protected where T: Sendable`)
// rather than the type's own declaration. The signature starts after any
// attributes; modifiers may precede the keyword.
func SwiftExtensionDecl(sig string) bool {
	sig, _, _ = strings.Cut(sig, "\n")
	for _, w := range strings.Fields(sig) {
		switch w {
		case "extension":
			return true
		case "public", "internal", "private", "fileprivate", "open", "package":
			continue
		}
		return false
	}
	return false
}

// swiftExtensionInitMark is appended to a Swift extension's signature, on a
// line of its own, by the candidate query when the extension declares an
// initialiser: `extension HTTPURLResponse { convenience init(statusCode:) }`.
const swiftExtensionInitMark = "declares init"

// SwiftExtensionInit reports whether the candidate query marked a Swift
// extension as declaring an initialiser, so that a call written as the type's
// name may construct through it.
func SwiftExtensionInit(sig string) bool {
	return strings.HasSuffix(sig, "\n"+swiftExtensionInitMark)
}

// settleSwiftTypes turns what readSignature left in SwiftHolds, the parameter
// types of a Swift function as written, into whether each can hold a function.
// A named type can where the run declares a typealias of that name for one, so
// the typealiases are read, once, when a type with a name is met.
func (c *CandidateCache) settleSwiftTypes(ctx context.Context, out map[string][]SymbolIndexEntry) error {
	for _, bucket := range out {
		for i := range bucket {
			e := &bucket[i]
			if e.Language != "swift" || !strings.HasSuffix(e.SwiftHolds, ":") {
				continue // another language's, or settled by an earlier chunk
			}
			if c.swiftAliases == nil && model.SwiftTypesNameOne(e.SwiftHolds) {
				if err := c.readSwiftAliases(ctx); err != nil {
					return err
				}
			}
			e.SwiftHolds = c.internKind(model.SwiftParamsHold(e.SwiftHolds, c.swiftAliases))
		}
	}
	return nil
}

func (c *CandidateCache) readSwiftAliases(ctx context.Context) error {
	rows, err := c.reg.db.QueryContext(ctx,
		`SELECT s.name, COALESCE(s.signature, '') FROM symbols s JOIN files f ON f.id = s.file_id
		  WHERE s.index_run_id = ? AND f.language = 'swift' AND s.kind = 'type_alias' LIMIT ?`,
		c.runID, maxSpellings)
	if err != nil {
		return fmt.Errorf("registry: load swift typealiases: %w", err)
	}
	defer func() { _ = rows.Close() }()
	written := map[string][]string{}
	for rows.Next() {
		var name, sig string
		if err := rows.Scan(&name, &sig); err != nil {
			return err
		}
		written[name] = append(written[name], sig)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	c.swiftAliases = model.SwiftFunctionAliases(written)
	return nil
}
