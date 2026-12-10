package pdg

// spec is what the graph builder needs to know of one language's parse tree.
type spec struct {
	grammar string

	// funcs are the node types analysed as functions.
	funcs map[string]bool
	// blocks hold a sequence of statements as their named children.
	blocks map[string]bool
	// idents are the node types that name a variable.
	idents map[string]bool
	// opaque nodes (nested functions, classes) are not read for uses or
	// definitions of the statement holding them.
	opaque map[string]bool
	// defs are the assignment-like node types and the field holding what
	// they assign; aug marks the ones that also read it (x += 1).
	defs map[string]defRule
	// notUse names (parent type, field) pairs whose identifier is a member
	// or a label, not a variable read; field "*" matches any child.
	notUse map[[2]string]bool
	// fallThrough is set when a switch case runs on into the next one
	// unless it breaks (TypeScript, Java).
	fallThrough bool
}

type defRule struct {
	field string // "" for the first named child
	aug   bool
	self  bool // the node itself is the target (an "as" target)
}

func set(ss ...string) map[string]bool {
	m := make(map[string]bool, len(ss))
	for _, s := range ss {
		m[s] = true
	}
	return m
}

var goSpec = &spec{
	grammar: "go",
	funcs:   set("function_declaration", "method_declaration", "func_literal"),
	blocks:  set("block", "statement_list"),
	idents:  set("identifier"),
	opaque:  set("func_literal"),
	defs: map[string]defRule{
		"short_var_declaration": {field: "left"},
		"assignment_statement":  {field: "left"},
		"var_spec":              {field: "name"},
		"const_spec":            {field: "name"},
		"inc_statement":         {aug: true},
		"dec_statement":         {aug: true},
		"range_clause":          {field: "left"},
		"receive_statement":     {field: "left"},
	},
	notUse: map[[2]string]bool{
		{"labeled_statement", "label"}: true,
		{"keyed_element", "key"}:       true,
	},
}

var pySpec = &spec{
	grammar: "python",
	funcs:   set("function_definition"),
	blocks:  set("block"),
	idents:  set("identifier"),
	opaque:  set("function_definition", "class_definition", "lambda"),
	defs: map[string]defRule{
		"assignment":           {field: "left"},
		"augmented_assignment": {field: "left", aug: true},
		"named_expression":     {field: "name"},
		"as_pattern_target":    {self: true},
	},
	notUse: map[[2]string]bool{
		{"attribute", "attribute"}:   true,
		{"keyword_argument", "name"}: true,
	},
}

func tsLike(grammar string) *spec {
	return &spec{
		grammar: grammar,
		funcs: set("function_declaration", "generator_function_declaration", "method_definition",
			"function_expression", "function", "arrow_function"),
		blocks: set("statement_block"),
		idents: set("identifier", "shorthand_property_identifier_pattern", "shorthand_property_identifier"),
		opaque: set("function_declaration", "generator_function_declaration", "function_expression", "function",
			"arrow_function", "class_declaration", "class"),
		defs: map[string]defRule{
			"variable_declarator":             {field: "name"},
			"assignment_expression":           {field: "left"},
			"augmented_assignment_expression": {field: "left", aug: true},
			"update_expression":               {field: "argument", aug: true},
		},
		notUse: map[[2]string]bool{
			{"labeled_statement", "label"}:  true,
			{"break_statement", "label"}:    true,
			{"continue_statement", "label"}: true,
		},
		fallThrough: true,
	}
}

var javaSpec = &spec{
	grammar: "java",
	funcs:   set("method_declaration", "constructor_declaration"),
	blocks:  set("block", "constructor_body"),
	idents:  set("identifier"),
	opaque:  set("lambda_expression", "class_body", "class_declaration"),
	defs: map[string]defRule{
		"variable_declarator":    {field: "name"},
		"assignment_expression":  {field: "left"},
		"update_expression":      {aug: true},
		"catch_formal_parameter": {field: "name"},
		"resource":               {field: "name"},
	},
	notUse: map[[2]string]bool{
		{"field_access", "field"}:     true,
		{"method_invocation", "name"}: true,
		{"labeled_statement", "*"}:    true,
		{"break_statement", "*"}:      true,
		{"continue_statement", "*"}:   true,
		{"method_reference", "*"}:     true,
	},
	fallThrough: true,
}

var specs = map[string]*spec{
	"go":         goSpec,
	"python":     pySpec,
	"typescript": tsLike("typescript"),
	"tsx":        tsLike("tsx"),
	"javascript": tsLike("javascript"),
	"jsx":        tsLike("javascript"),
	"java":       javaSpec,
}

// paramSkipFields are the fields of a parameter that do not name it.
var paramSkipFields = set("type", "value", "default", "return_type", "annotation")

// commentTypes are never statements.
var commentTypes = set("comment", "line_comment", "block_comment")
