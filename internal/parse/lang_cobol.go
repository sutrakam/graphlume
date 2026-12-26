package parse

import (
	"strings"

	ts "github.com/odvcencio/gotreesitter"
)

// COBOL. What the index holds, see fixtures/langs/cobol/expected.tsv.
//
//   - PROGRAM-ID names a program, held as a package: a program is the unit
//     other programs CALL, and it owns the paragraphs below it;
//   - every paragraph and section header of the PROCEDURE DIVISION is a
//     function (PERFORM targets). The grammar lexes the header with its
//     full stop, and a section with its SECTION keyword, so the name is cut
//     back to the first word;
//   - level 01 and level 77 data items are variables (a group item and each
//     elementary 77). Subordinate items (05, 10, ...), 88-level condition
//     names, FD file names and SELECT names are not definitions.
//
// PERFORM names a paragraph or section and CALL "NAME" a program: each is a
// call reference (a CALL's quotes are cut from the name). MOVE and the other
// statements are neither definitions nor calls.
//
// The grammar gives a paragraph no body: its header and the statements after it
// are siblings. A paragraph runs to the next header and a section to the next
// section (cobolBodies), so a PERFORM belongs to the paragraph it is written in.
//
// EXEC SQL and EXEC CICS blocks are taken out before the parse, and a program in
// free format is moved to the columns the grammar reads (mask_cobol.go).
func init() {
	registerDefinitions("cobol", cobolDefinitions, true)
	registerNameFix("cobol", cobolName)
	definitionRefiners["cobol"] = cobolBodies
	registerReadable("cobol", cobolWithoutExec)
	lineRewriters["cobol"] = cobolFixedFormat
}

// cobolBodies ends each paragraph and section at the last statement before the
// header that closes it.
func cobolBodies(root *ts.Node, lang *ts.Language, _ string, _ []byte, tags []ts.Tag) map[uint32]definitionFix {
	fixes := map[uint32]definitionFix{}
	stack := []*ts.Node{root}
	for len(stack) > 0 {
		n := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		kids := n.Children()
		// The end of what follows a header, up to the next paragraph header and
		// up to the next section header, read from the last child back.
		var paragraph, section *ts.Node
		for i := len(kids) - 1; i >= 0; i-- {
			k := kids[i]
			if k == nil {
				continue
			}
			switch k.Type(lang) {
			case "paragraph_header":
				if paragraph != nil {
					fixes[k.StartByte()] = cobolEnd(paragraph)
				}
				if section == nil {
					section = k
				}
				paragraph = nil
			case "section_header":
				if section != nil {
					fixes[k.StartByte()] = cobolEnd(section)
				}
				paragraph, section = nil, nil
			case "comment", "comment_entry":
			default:
				if paragraph == nil {
					paragraph = k
				}
				if section == nil {
					section = k
				}
				if k.ChildCount() > 0 {
					stack = append(stack, k)
				}
			}
		}
	}
	return fixes
}

func cobolEnd(last *ts.Node) definitionFix {
	end := last.EndPoint()
	return definitionFix{endLine: int(end.Row) + 1, endCol: int(end.Column)}
}

// cobolName cuts a paragraph or section header back to its name: the first
// word, without the full stop.
func cobolName(name string) string {
	if f := strings.Fields(name); len(f) > 0 {
		name = f[0]
	}
	return strings.Trim(strings.TrimSuffix(name, "."), `"'`)
}

const cobolDefinitions = `
(perform_procedure (label (qualified_word . (WORD) @name))) @reference.call
(call_statement . (string) @name) @reference.call
(program_definition (identification_division (program_name) @name)) @definition.module
(paragraph_header) @name @definition.function
(section_header) @name @definition.function
(data_description (level_number) @_l (entry_name) @name (#match? @_l "^(0?1|77)$")) @definition.variable
`
