package parse

import (
	"path"
	"strings"
)

// Protocol Buffers. What the index holds, see fixtures/langs/proto/expected.tsv.
//
// The inferred query tags message, enum, service and rpc correctly but with
// kinds the index does not know (message, service and rpc became `function`),
// so listing classes returned almost nothing; and it also tags every enum
// value. It is replaced.
//
//   - message is a class, nested messages included;
//   - enum is a class, nested enums included;
//   - service is an interface, and each rpc in it is a method;
//   - a field declared inside an `extend` block (a custom option or an
//     extension of another message) is a field: it adds a name to the package
//     that no message declares.
//
// Not definitions: ordinary message fields and oneof groups (they belong to the
// message that holds them and a large schema would add thousands of them),
// enum values, `reserved`, `option`, and the `extend` block itself, which has
// no name of its own.
//
// Cross-file types. A proto file names another by `import "a/b.proto";` (also
// `import public` and `import weak`), a path relative to an include root and
// never to the importing file. protoImport drops the extension, which is what
// the resolver compares with a file's repository path. A type written where a
// field, a map value, a oneof member, an extension or an rpc request or reply
// names it is a use of that type: `reference.type`, bound to a message or enum
// of the files the import chain reaches, the last name of a qualified
// `pkg.Message` being the one looked up.
func init() {
	registerDefinitions("proto", protoDefinitions, true)
	registerImportFix("proto", protoImport)
}

// protoImport rewrites an import path to the repository path of the file it
// names, without the extension. A path that climbs out of the repository names
// no file in it and is dropped. A well-known import (`google/protobuf/any.proto`)
// stays as written: the resolver binds it to a vendored copy if the repository
// holds one and calls it external otherwise.
func protoImport(_ string, imp Import) []Import {
	p := strings.TrimSuffix(path.Clean(imp.Path), ".proto")
	if p == "" || p == "." || strings.HasPrefix(p, "..") {
		return nil
	}
	imp.Path = p
	return []Import{imp}
}

const protoDefinitions = `
(message (message_name (identifier) @name)) @definition.class
(enum (enum_name (identifier) @name)) @definition.class
(service (service_name (identifier) @name)) @definition.interface
(rpc (rpc_name (identifier) @name)) @definition.method
(extend (message_body (field (identifier) @name) @definition.field))
(message_or_enum_type (identifier) @name .) @reference.type
`
