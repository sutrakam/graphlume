package infer

import "strings"

// ResolutionReason is the rule that bound a reference, as a value rather
// than the text stored on the edge. The text stays what it is (it is what a
// person reads, and rules append qualifiers to it); ClassifyReason maps it
// back to the rule, so precision can be grouped by rule and a consumer can
// ask what a rule claims without parsing prose.
type ResolutionReason uint8

// The reasons, one per rule. Append only: the numbers are not stored, but
// tests and calibration tables name them.
const (
	ReasonUnknown ResolutionReason = iota
	ReasonEnclosingScope
	ReasonSameFile
	ReasonSameFileSeveral
	ReasonSameFileOtherType
	ReasonRequiredOtherType
	ReasonEnclosingType
	ReasonNestedType
	ReasonSamePackage
	ReasonSameDirectory
	ReasonSameModuleDirectory
	ReasonImportedByName
	ReasonReExported
	ReasonStaticImport
	ReasonQualifiedModule
	ReasonQualifiedPackage
	ReasonQualifiedFile
	ReasonOwnExports
	ReasonImportedObject
	ReasonStatedType
	ReasonNamedType
	ReasonConstructs
	ReasonExtension
	ReasonNamedAfterType
	ReasonOnlyMember
	ReasonOnlyType
	ReasonOnlyFree
	ReasonUniqueName
	ReasonUniqueInSubproject
	ReasonOnlyMacro
	ReasonOnlyCommand
	ReasonMultipleImports
	ReasonReceiverType
	ReasonTypeGlobal
	ReasonSingleImportedPackage
	ReasonClassImport
	ReasonConftest
	ReasonUsedModule
	ReasonMacroSameFile
	ReasonModuleOutput
	ReasonSiblingMethod
	ReasonDeclaredGlobal
)

// reasonTable maps the stable head of each reason text to its rule.
// ClassifyReason takes the longest head that matches, so a head that starts
// another cannot shadow it.
var reasonTable = []struct {
	head   string
	reason ResolutionReason
	name   string
}{
	{ruleEnclosingScope, ReasonEnclosingScope, "enclosing_scope"},
	{ruleSameFileSeveral, ReasonSameFileSeveral, "same_file_several"},
	{ruleSameFileOtherType, ReasonSameFileOtherType, "same_file_other_type"},
	{ruleSameFile, ReasonSameFile, "same_file"},
	{ruleRequiredOtherType, ReasonRequiredOtherType, "required_other_type"},
	{ruleEnclosingType, ReasonEnclosingType, "enclosing_type"},
	{ruleNestedType, ReasonNestedType, "nested_type"},
	{ruleSamePackage, ReasonSamePackage, "same_package"},
	{"same directory", ReasonSameDirectory, "same_directory"},
	{"declared in a file of the same module directory", ReasonSameModuleDirectory, "same_module_directory"},
	{ruleImportedByName, ReasonImportedByName, "imported_by_name"},
	{ruleReExported, ReasonReExported, "re_exported"},
	{ruleStaticImport, ReasonStaticImport, "static_import"},
	{ruleQualifiedModule, ReasonQualifiedModule, "qualified_module"},
	{ruleQualifiedPackage, ReasonQualifiedPackage, "qualified_package"},
	{ruleQualifiedFile, ReasonQualifiedFile, "qualified_file"},
	{ruleNamespace, ReasonQualifiedFile, "qualified_namespace"},
	{ruleOwnExports, ReasonOwnExports, "own_exports"},
	{ruleImportedObject, ReasonImportedObject, "imported_object"},
	{ruleStatedType, ReasonStatedType, "stated_type"},
	{ruleNamedType, ReasonNamedType, "named_type"},
	{ruleConstructs, ReasonConstructs, "constructs"},
	{ruleExtension, ReasonExtension, "extension"},
	{ruleNamedAfterType, ReasonNamedAfterType, "named_after_type"},
	{ruleOnlyMember, ReasonOnlyMember, "only_member"},
	{ruleOnlyType, ReasonOnlyType, "only_type"},
	{ruleOnlyFree, ReasonOnlyFree, "only_free"},
	{"unique name in repository", ReasonUniqueName, "unique_name"},
	{"unique name in service subproject", ReasonUniqueInSubproject, "unique_in_subproject"},
	{"the only macro of this name in the repository", ReasonOnlyMacro, "only_macro"},
	{"the only command of that name in the repository", ReasonOnlyCommand, "only_command"},
	{"multiple matches among imports", ReasonMultipleImports, "multiple_imports"},
	{"receiver type matches", ReasonReceiverType, "receiver_type"},
	{"receiver matches", ReasonReceiverType, "receiver_type"},
	{"a type global by name", ReasonTypeGlobal, "type_global"},
	{"single match in an imported package", ReasonSingleImportedPackage, "single_imported_package"},
	{"the class an import names", ReasonClassImport, "class_import"},
	{"defined in ancestor conftest.py", ReasonConftest, "conftest"},
	{"defined by a module this one `use`s", ReasonUsedModule, "used_module"},
	{"macro defined in the same file", ReasonMacroSameFile, "macro_same_file"},
	{"the output of the module whose source the block names", ReasonModuleOutput, "module_output"},
	{ruleSiblingMethod, ReasonSiblingMethod, "sibling_method"},
	{ruleDeclaredGlobal, ReasonDeclaredGlobal, "declared_global"},
}

// ClassifyReason returns the rule a stored reason text came from, or
// ReasonUnknown. Qualifiers a rule appends (after ";", "," or " (") do not
// change the answer.
func ClassifyReason(text string) ResolutionReason {
	best, bestLen := ReasonUnknown, 0
	for _, e := range reasonTable {
		if len(e.head) > bestLen && strings.HasPrefix(text, e.head) {
			best, bestLen = e.reason, len(e.head)
		}
	}
	return best
}

// ReasonKey is the calibration key of a stored reason text: the stable name of
// its rule, so a qualifier a rule appends (a type or symbol name) never makes a
// cell of its own. Text that matches no rule is "unknown".
func ReasonKey(text string) string { return ClassifyReason(text).String() }

// String is the reason's stable name, for calibration tables and JSON.
func (r ResolutionReason) String() string {
	for _, e := range reasonTable {
		if e.reason == r {
			return e.name
		}
	}
	return "unknown"
}

// ClaimsRepositoryUniqueness reports whether the rule rests on "the only one
// in the repository", which a candidate set chosen by the source (the
// guided second look) cannot show.
//
// The set is the one claimsRepositoryUniqueness used before this type
// existed. ReasonOnlyMacro and ReasonOnlyCommand make the same kind of claim
// and are not in it; adding them changes what the guided pass binds, which
// is W8's calibration call, not a refactor's.
func (r ResolutionReason) ClaimsRepositoryUniqueness() bool {
	switch r {
	case ReasonUniqueName, ReasonOnlyMember, ReasonOnlyType, ReasonOnlyFree, ReasonExtension:
		return true
	}
	return false
}

// ClaimsPackageUniqueness reports whether the rule rests on "the only module
// beneath an imported package that defines it", which a candidate set chosen
// by the source cannot show either: it does not hold every file beneath the
// package.
func (r ResolutionReason) ClaimsPackageUniqueness() bool {
	return r == ReasonReExported || r == ReasonQualifiedPackage
}
