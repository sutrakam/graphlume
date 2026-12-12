// Package archtest holds static invariant checks over GraphLume's own source.
// Its tests load the module with golang.org/x/tools/go/packages, type-check
// it, and walk the syntax for calls and literals that break a rule. Each rule
// is also run on a fixture under testdata/ that plants a violation, so a rule
// that stops matching anything fails its own test.
//
// The rules, one file each:
//
//  1. writer_test.go: writes to the index go through the writer.
//  2. fsroot_test.go: the walk opens repository files only through the root
//     helpers.
//  3. network_test.go: every outbound connection goes through
//     internal/download.
//  4. confidence_test.go: an inferred binding is high only when one candidate
//     was left.
//  5. mcpresult_test.go: MCP tool answers are framed in one place.
//  6. exec_test.go: no program is run by a name this package did not fix.
//  7. atomicwrite_test.go: the CLI replaces a file's content atomically.
//  8. listenhost_test.go: every server bind names its host.
//  9. mcpscope_test.go: MCP tools are registered only through the scope
//     allow-list.
//  10. subprocenv_test.go: no started program gets a PATH this package did
//     not vouch for.
//  11. boundedread_test.go: reads of repository-controlled files are bounded
//     and refuse devices.
//  12. exactedge_test.go: an edge is marked exact only where a line-level
//     match is held.
//  13. doublestar_test.go: no recursive "**" matcher outside
//     internal/globmatch.
//  14. gitexec_test.go: git runs only through internal/gitexec.
//  15. childenv_test.go: no subprocess gets os.Environ(); children get
//     internal/childenv's allow-listed environment.
//  16. csvcell_test.go: every CSV cell is written through internal/csvcell.
//
// The package has no non-test code beyond this comment.
package archtest
