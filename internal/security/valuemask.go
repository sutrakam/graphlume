package security

import "strings"

// Value masking: configuration languages whose literals are settings.
//
// Redact removes what LOOKS like a credential. In a Terraform file that is not
// enough: `default = "hunter2"` on a variable, a Lambda's environment map and
// a heredoc of user data are values whatever they look like, and the infra and
// config commands promise that values are never stored or printed. For these
// languages every literal on the right of `=` is masked before the text is
// stored or served; keys, block headers, references and functions stay, so an
// excerpt still shows the shape of the configuration.
//
// A masker is per language and keyed by file name. Each one is a hand-written,
// linear lexer over the standard library, like the rest of this package (see
// the package comment): no grammar and no dependency sits in this path.

// ValuePlaceholder replaces a masked literal.
const ValuePlaceholder = redactPrefix + "value]"

type valueMasker struct {
	name  string
	match func(base string) bool
	mask  func(content string) (string, int)
}

// valueMaskers is the per-language table. HCL is the first entry; a language
// added here is masked by RedactFile and MaskValues everywhere at once.
var valueMaskers = []valueMasker{
	{name: "hcl", match: isHCLName, mask: maskHCLValues},
}

// isHCLName is Terraform (.tf), OpenTofu (.tofu) and the HCL family (.hcl:
// Packer, Terragrunt, Nomad). .tfvars is not here: IsSensitivePath suppresses
// it whole.
func isHCLName(base string) bool {
	return strings.HasSuffix(base, ".tf") || strings.HasSuffix(base, ".tofu") || strings.HasSuffix(base, ".hcl")
}

// MaskValues masks the value literals of a configuration language, chosen by
// path, and reports how many it masked. Text of any other language is
// returned unchanged. The result has the same number of lines as content.
func MaskValues(path, content string) (string, int) {
	base := strings.ToLower(strings.ReplaceAll(path, `\`, "/"))
	if i := strings.LastIndexByte(base, '/'); i >= 0 {
		base = base[i+1:]
	}
	for _, m := range valueMaskers {
		if m.match(base) {
			return m.mask(content)
		}
	}
	return content, 0
}
