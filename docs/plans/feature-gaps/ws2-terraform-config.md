# WS2 Terraform/IaC and config keys (G6) — no values stored, honest joins, env-block keys

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Make Terraform a first-class, value-free part of the graph.
- No Terraform value is stored or printed, anywhere. Today `default = "hunter2"` and every Lambda, ECS and Kubernetes env value reach `files_fts`, `search`, `context`, `explore` and `outline`.
- A Terraform input variable is its own kind of configuration key. `os.Getenv("region")` no longer binds to `variable "region"`. The only bridges are `TF_VAR_<name>` and explicit env-injection blocks.
- `graphlume config` counts the readers of every declaration of a key, not only the last one.
- Deployment units are named by Terraform address, so `aws_instance.web` and `aws_security_group.web` are two nodes, and so are `provider.aws` and `provider.aws.west`.
- The env-var NAMES that Lambda, ECS, Kubernetes, Cloud Run and Azure app resources inject are read from the HCL syntax tree and joined to the code that reads them.

**Architecture:**
- **Value masking.** A per-language masking hook is added in `internal/security` (`valuemask.go`). It is a stdlib-only, linear lexer, and its first entry is HCL (`hclmask.go`).
  - `security.RedactFile` runs it before `Redact`. That one change covers the FTS index on both write paths (`pipeline/sink.go:225`, `pipeline/incremental.go:384`), every excerpt (they are read from FTS: `registry.FileExcerpt`) and `export`.
  - The three outputs read from disk call `security.MaskValues` directly: MCP `outline` and `skeleton`, CLI `outline`, and `dryrun` signatures.
  - `*.tfstate` and `*.tfstate.backup` join `*.tfvars` as wholly suppressed files.
- **One tree.** `internal/parse` reads `TerraformFacts` from the HCL tree it already builds for symbols (`hclfacts.go`, `hclenv.go`): block addresses, the provider alias, and the env-key names with form and confidence.
  - `internal/analyze/infra/terraform.go` stops scanning text. The pipeline hands it `parse.Result.Terraform`, and `infra --disk` calls `parse.ReadTerraform`.
  - The infra report, the symbols and the units therefore come from one parse, under one naming rule (`hclAddress`).
- **Namespaces.** Terraform variables become `tfvar:<name>` configuration nodes. `registry.BindConfigUsages` splits declared keys into three sets: Terraform variables, env-shaped keys (`.env` and deployment manifests) and application config.
  - An env read binds to an env-shaped key only by its exact name.
  - The relaxed spellings stay for application config.
  - `TF_VAR_x` binds to `var.x`.
- **Report.** `ConfigReport` keys entries by namespace and name, and maps every declaration's symbol id to its entry.
- **Speed.** The HCL definitions-and-references query shrinks from 13 patterns to 5. Each pattern walks the whole tree and allocates as it goes. Kinds and addresses are derived in the existing tag adjuster.
- No migration, and no new table.

**Tech Stack:** Go 1.26, pure Go (`CGO_ENABLED=0`), gotreesitter v0.57.0 HCL grammar, SQLite through `internal/store`, cobra CLI, `testing` fuzz targets.

---

## Scope

| ID | defect / gap | task |
|---|---|---|
| G6 / D-SECRET | `.tfstate` is not secret-bearing: it is indexed as JSON | 1 |
| G6 / D-SECRET | `.tf` value literals are stored in `files_fts` and `defs_fts`. They come back from `search`, `context --json` and `explore` excerpts | 2 |
| G6 / D-SECRET | `outline main.tf` (CLI and MCP), MCP `skeleton` and `dryrun` signatures print values read from disk | 3 |
| G6 / D3 | `aws_instance.web` and `aws_security_group.web` share one unit, and so do `provider aws` and `aws.west` | 4 |
| G6 / minor | stale "nothing parses HCL" comments (`infra/infra.go:56-59`, `terraform.go:9-29`) | 4 |
| G6 / D2 | the config report keeps the last declaration per name and loses readers bound to the others | 5 |
| G6 / D1 | Terraform `variable "region"` binds `os.Getenv("region")` and `os.Getenv("REGION")` at high | 6 |
| G6 / D1 | env reads case-fold onto env declarations (`.env`, manifests) | 7 |
| G6 / GAP | env-injection key names are not extracted (Lambda, ECS, Kubernetes, Cloud Run, Azure) | 8 |
| G6 / minor | the index view prints `modules/net/main.tf []`, while `--disk` prints `[terraform]` | 9 |
| G6 / minor | the `(sensitive)` label on a key set differs between the index and `--disk` | 9 |
| G6 / PERF | an 8 MiB `.tf` costs 32-40 s and 2.0 GB RSS. The HCL query allocates 2x its own tree | 10, 13 |

The catalog assumed things that are wrong here. Trust the code:
- **No `internal/analyze/iac` package.** Deployment manifests live in `internal/analyze/infra`, and HCL definitions already come from tree-sitter (`internal/parse/lang_hcl.go`).
- **Linking to `internal/analyze/config` keys is not enough.** That join is exactly what produced D1.

## Decisions needed from owner

1. **How much of a `.tf` file is masked in stored and served text.** *Recommended: every string, heredoc and number on the right of `=`*, including `source`, `version` and `alias`.
   - The index already holds these as import rows and symbol names, so masking them in text costs nothing a query needs.
   - The alternative is an allow-list of "harmless" attributes, and one wrong entry leaks a value.
   - Masking also hides key names written as values, such as `name = "K8S_ENV_KEY"` inside `env {}`. Text search for that name stops finding the `.tf` file, but `config`, `infra --key` and the graph still name the key.
2. **Env reads match env declarations case-sensitively** (Task 7). *Recommended: yes*, as the verified finding requires: env vars are case-sensitive on Unix.
   - What changes: `os.Getenv("database_url")` stops binding to a `.env` `DATABASE_URL` and is reported as undeclared.
   - What stays: Spring/Viper reads keep the relaxed spellings, and an env read of `DATABASE_URL` still binds to `database.url` in `application.yml`.
3. **The memory budget for an 8 MiB `.tf`.** *Recommended: accept the budgets in Task 13 and keep 8 MiB opt-in.*
   - The default `index.max_file_bytes` is 2 MiB.
   - The verified "under 400 MB" target is not reachable while a whole file is parsed: the gotreesitter HCL tree alone holds about 200 bytes per source byte (measured: 410 MiB live for a 2 MiB file, so about 1.6 GB for 8 MiB).
   - The alternative is a lower parse ceiling for HCL than for other languages. That drops the symbols of large generated modules.
4. **Unit names change in `infra` output** from `web` to `aws_instance.web` (Task 4). *Recommended: accept.* It is the D3 fix, and it matches the symbol names.
   - A Terraform unit is no longer a separate `deployment_unit` node: its row points at the block's own definition (`class`/`package`).
   - JSON consumers that keyed on the bare label must read `name` as an address.

## Rebase risk

- **Lane A (protocol):** `internal/mcp/tools.go` (outline excerpt, config tool description), `internal/mcp/skeleton.go` and `internal/mcp/repofile.go`. Max-bytes caps wrap `reply`. This plan only changes the `Excerpt` values passed in.
- **Lane C (analysis):**
  - `internal/pipeline/pipeline.go:737` and `internal/pipeline/incremental.go:707` (generated-to-source redirects and `--workspace` touch `processFile`).
  - `internal/registry/*` (schema columns).
- **Lane E (agentic):** `verify` check C ("new config keys") compares configuration keys across runs. Terraform variables become `tfvar:<name>` FQNs, so that check must treat that prefix as Terraform variables. Use `model.TerraformVarFQNPrefix` (Task 6).
- **Lane G (semantic):** definition text fed to embeddings comes from the masked FTS text after Task 2. No code conflict.

## File Structure

| File | Responsibility |
|---|---|
| `internal/security/valuemask.go` (new) | per-language masking table, `MaskValues`, `ValuePlaceholder` |
| `internal/security/hclmask.go` (new) | HCL value-literal lexer (stdlib, linear, explicit stack) |
| `internal/security/valuemask_test.go` (new) | masking tests |
| `internal/security/paths.go` | `.tfstate`, `.tfstate.backup` suppressed whole |
| `internal/security/redact.go` | `RedactFile` masks before `Redact` |
| `internal/security/fuzz_test.go`, `bench_test.go` | fuzz targets and a benchmark for the masker |
| `internal/mcp/repofile.go`, `tools.go`, `skeleton.go` | outline and skeleton excerpts masked |
| `internal/cli/prune.go` | CLI outline masked |
| `internal/capability/dryrun/patch.go` | signatures compared as indexed |
| `internal/cli/terraform_values_test.go` (new) | end-to-end "no value anywhere" test |
| `internal/parse/hclfacts.go` (new) | `TerraformFacts`, block reader, `ReadTerraform`, `hclAddress` |
| `internal/parse/hclenv.go` (new) | env-key readers per resource type |
| `internal/parse/hclfacts_test.go` (new) | facts and allocation tests |
| `internal/parse/parse.go`, `generic.go`, `lang_hcl.go` | `Result.Terraform`, hook, one naming rule, consolidated query |
| `internal/analyze/infra/terraform.go` | rewritten onto `TerraformFacts` |
| `internal/analyze/infra/infra.go` | `ParseParsed`, `Unit.Recovered`, `EnvKey.Confidence`, key-set rules, comments |
| `internal/analyze/infra/infra_test.go`, `fuzz_test.go` | address, env and recovery tests |
| `internal/pipeline/infra.go`, `pipeline.go`, `incremental.go` | facts from the one parse, FQN per namespace, confidence |
| `internal/pipeline/terraform_units_test.go` (new) | one node per Terraform block |
| `internal/pipeline/terraform_config_test.go` (new) | pipeline joins |
| `pkg/model/model.go`, `internal/analyze/analyze.go` | `TerraformVarFQNPrefix`, `TerraformVarFQN` |
| `internal/analyze/config/config.go` | `IsEnvFile` |
| `internal/registry/configdeps.go` | namespaced binding, exact env matching, report keyed per declaration |
| `internal/registry/configbind_test.go` (new) | binder and report tests |
| `internal/cli/configdeps.go`, `infra.go`, `internal/mcp/discovery.go` | display names, parity, help |
| `docs/…`, `CHANGELOG.md` | user-facing text |

---

## Task 1: Terraform state is a credentials file

**Files:**
- Modify: `internal/security/paths.go:44-47`
- Test: `internal/security/paths_test.go`

- [ ] **Step 1: Write the failing test.** Append to `internal/security/paths_test.go`:

```go
// Terraform state is every attribute of every managed resource in plain JSON:
// generated passwords, private keys, connection strings. It was indexed as
// JSON and served through search, with only credential-shaped values
// redacted. A variables file (.tfvars, *.auto.tfvars) is suppressed already
// and is pinned here beside it.
func TestTerraformStateIsSuppressedWhole(t *testing.T) {
	for _, p := range []string{
		"terraform.tfstate", "envs/prod/terraform.tfstate.backup", "state/network.tfstate",
		"prod.auto.tfvars", "env/prod.tfvars",
	} {
		if !IsSensitivePath(p) {
			t.Errorf("IsSensitivePath(%q) = false, want true", p)
		}
		if !IsSecretBearingPath(p) {
			t.Errorf("IsSecretBearingPath(%q) = false, want true", p)
		}
	}
	for _, p := range []string{"main.tf", ".terraform.lock.hcl", "modules/net/variables.tf"} {
		if IsSensitivePath(p) {
			t.Errorf("IsSensitivePath(%q) = true: Terraform source is not a credentials file", p)
		}
	}
}
```

- [ ] **Step 2: Run it and see it fail.**

Run: `GOPROXY=off go test ./internal/security -run TestTerraformStateIsSuppressedWhole -count=1`

Expected: `FAIL`. The test reports `IsSensitivePath("terraform.tfstate") = false, want true` and the same for the other two state paths.

- [ ] **Step 3: Implement.** In `internal/security/paths.go` replace the `sensitiveExts` declaration (lines 44-47) with:

```go
var sensitiveExts = []string{
	".pem", ".key", ".p12", ".pfx", ".jks", ".keystore", ".ppk",
	".gpg", ".asc", ".kdbx", ".tfvars",
	// Terraform state holds every attribute of every managed resource as
	// plain JSON, generated secrets included, whatever the configuration that
	// produced it looked like.
	".tfstate", ".tfstate.backup",
}
```

- [ ] **Step 4: Run it and see it pass.**

Run: `GOPROXY=off go test ./internal/security -count=1`

Expected: `ok`.

- [ ] **Step 5: Commit.**

```bash
git add internal/security/paths.go internal/security/paths_test.go
git commit -m "Suppress Terraform state files whole, like .tfvars"
```

---

## Task 2: HCL value literals are masked before they are stored

**Files:**
- Create: `internal/security/valuemask.go`, `internal/security/hclmask.go`, `internal/security/valuemask_test.go`
- Modify: `internal/security/redact.go:120-123`, `internal/security/doc.go:37-41`, `internal/security/fuzz_test.go`, `internal/security/bench_test.go`
- Test: `internal/security/valuemask_test.go`, `internal/cli/terraform_values_test.go` (search part, created in Task 3)

- [ ] **Step 1: Write the failing test.** Create `internal/security/valuemask_test.go`:

```go
package security

import (
	"strings"
	"testing"
)

// terraformValues has a value in every place HCL lets one be written, and
// none of them is shaped like a credential. That is why Redact alone let
// every one through into the index.
const terraformValues = `variable "db" {
  type      = string
  sensitive = true
  default   = "hunter2-tfdefault"
}

locals {
  motd   = "plain-local-value-77"
  prefix = "app-${var.region}"
}

resource "aws_instance" "web" {
  count     = 9073313
  tags      = { "Owner" = "team-value-x" }
  user_data = <<-EOT
    echo heredoc-body-secret-55
  EOT
}

resource "aws_lambda_function" "fn" {
  environment {
    variables = {
      LAMBDA_ONLY_KEY = "lambda-value-abc"
    }
  }
}

output "first" {
  value = aws_instance.web[0].id
}
`

var terraformPlanted = []string{
	"hunter2-tfdefault", "plain-local-value-77", "app-", "9073313",
	"team-value-x", "heredoc-body-secret-55", "lambda-value-abc",
}

func TestRedactFileMasksTerraformValues(t *testing.T) {
	out, findings := RedactFile("infra/main.tf", terraformValues)
	for _, v := range terraformPlanted {
		if strings.Contains(out, v) {
			t.Errorf("value %q survived RedactFile:\n%s", v, out)
		}
	}
	for _, keep := range []string{
		`variable "db" {`, `resource "aws_instance" "web" {`, `resource "aws_lambda_function" "fn" {`,
		"sensitive = true", "LAMBDA_ONLY_KEY =", `"Owner" =`, "${var.region}",
		"aws_instance.web[0].id", "user_data = <<-EOT", "  EOT",
	} {
		if !strings.Contains(out, keep) {
			t.Errorf("structure %q was masked with the values:\n%s", keep, out)
		}
	}
	if got, want := strings.Count(out, "\n"), strings.Count(terraformValues, "\n"); got != want {
		t.Errorf("%d lines out, %d in: every stored line number would drift", got, want)
	}
	if len(findings) != 0 {
		t.Errorf("masked values were counted as credentials found: %v", findings)
	}
}

func TestMaskValuesIsPerLanguage(t *testing.T) {
	goSrc := "package x\n\nconst motd = \"plain-local-value-77\"\n"
	if out, n := MaskValues("x.go", goSrc); out != goSrc || n != 0 {
		t.Errorf("Go source was masked (%d): %q", n, out)
	}
	for _, p := range []string{"main.tf", `infra\app.TF`, "x.tofu", "packer/build.pkr.hcl"} {
		if _, n := MaskValues(p, "a = \"v\"\n"); n != 1 {
			t.Errorf("MaskValues(%q) masked %d literals, want 1", p, n)
		}
	}
	out, _ := MaskValues("main.tf", terraformValues)
	if again, _ := MaskValues("main.tf", out); again != out {
		t.Errorf("masking masked text changed it:\n%s\n---\n%s", out, again)
	}
}
```

- [ ] **Step 2: Run it and see it fail.**

Run: `GOPROXY=off go test ./internal/security -run 'TestRedactFileMasksTerraformValues|TestMaskValuesIsPerLanguage' -count=1`

Expected: a build failure, `undefined: MaskValues` (from the second test).

To see the defect reproduced first, add `TestRedactFileMasksTerraformValues` alone and run it on 90d7c8f: `FAIL: value "hunter2-tfdefault" survived RedactFile`, and the same for every planted value.

- [ ] **Step 3: Implement.** Create `internal/security/valuemask.go`:

```go
package security

import "strings"

// Value masking: configuration languages whose literals are settings.
//
// Redact removes what LOOKS like a credential. In a Terraform file that is
// not enough: `default = "hunter2"` on a variable, a Lambda's environment map
// and a heredoc of user data are values whatever they look like, and the
// infra and config commands promise that values are never stored or printed.
// For these languages every literal on the right of `=` is masked before the
// text is stored or served. Keys, block headers, references and functions
// stay, so an excerpt still shows the shape of the configuration.
//
// A masker belongs to a language and is chosen by file name. Each is a hand-written,
// linear lexer over the standard library, like the rest of this package (see
// the package comment): no grammar and no dependency sits in this path.

// ValuePlaceholder replaces a masked literal.
const ValuePlaceholder = redactPrefix + "value]"

type valueMasker struct {
	name  string
	match func(base string) bool
	mask  func(content string) (string, int)
}

// valueMaskers is the per-language table. A language added here is masked by
// RedactFile and MaskValues everywhere at once.
var valueMaskers = []valueMasker{
	{name: "hcl", match: isHCLName, mask: maskHCLValues},
}

// isHCLName matches Terraform (.tf), OpenTofu (.tofu) and the HCL family
// (.hcl: Packer, Terragrunt, Nomad). .tfvars is not here, because
// IsSensitivePath suppresses it whole.
func isHCLName(base string) bool {
	return strings.HasSuffix(base, ".tf") || strings.HasSuffix(base, ".tofu") || strings.HasSuffix(base, ".hcl")
}

// MaskValues masks the value literals of a configuration language, chosen by
// path, and reports how many it masked. Text of any other language comes back
// unchanged. The result has exactly as many lines as content.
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
```

Create `internal/security/hclmask.go`:

```go
package security

import "strings"

// maskHCLValues replaces every value literal in HCL text with ValuePlaceholder
// and reports how many it replaced. A value literal is a quoted string's
// literal text, a heredoc's body or a number.
//
// What is kept is what says what the configuration IS, never what it is set
// to:
//   - block keywords and their labels (`resource "aws_instance" "web"`);
//   - attribute and object keys (`DB_PASSWORD =`, `"Content-Type" =`);
//   - references and function calls (`var.region`, `jsonencode(...)`);
//   - the interpolations inside a template: `"${local.prefix}-sg"` keeps `${local.prefix}`;
//   - true, false and null;
//   - comments;
//   - a traversal index (`aws_instance.web[0]`).
//
// It makes one pass, and finding where a string ends is its only lookahead.
// Every line of the input is a line of the output, so line numbers in the index
// are the file's. Nesting (a string inside an interpolation inside a string)
// is tracked on an explicit stack, never by recursion, so hostile input cannot
// exhaust the goroutine stack.
func maskHCLValues(src string) (string, int) {
	m := &hclMasker{src: src}
	m.out.Grow(len(src))
	m.run()
	return m.out.String(), m.masked
}

type hclMasker struct {
	src    string
	out    strings.Builder
	masked int
}

// hclFrame is one context the lexer is inside. The bottom frame is the file's
// top level. A quoted template being masked pushes a string frame, and an
// interpolation inside it pushes a code frame.
type hclFrame struct {
	str bool
	// depth counts the braces opened inside an interpolation since it began,
	// so its closing brace can be told from an object's.
	depth int
	// lit is true while a string frame's current run of literal text has had
	// its placeholder written.
	lit bool
}

func (m *hclMasker) run() {
	src := m.src
	stack := []hclFrame{{}}
	// brackets is the top level's open { [ (, for telling an object key
	// from a value.
	var brackets []byte
	// lineStart: nothing but space since the last newline.
	// header: every token on this line so far was an identifier or a
	// label, so a string here is a block label.
	// elemStart: the next token begins an element of the innermost
	// bracket, which is where an object key is written.
	lineStart, header, elemStart := true, false, true

	for i := 0; i < len(src); {
		c := src[i]
		if c == '\n' {
			// HCL ends a quoted template at the line. So does this lexer, from
			// any depth, which keeps every line its own.
			stack = stack[:1]
			m.out.WriteByte(c)
			i++
			lineStart, header, elemStart = true, false, true
			continue
		}
		top := &stack[len(stack)-1]

		if top.str {
			switch {
			case c == '"':
				m.out.WriteByte(c)
				stack = stack[:len(stack)-1]
				i++
			case (c == '$' || c == '%') && strings.HasPrefix(src[i+1:], string(c)+"{"):
				m.literal(top) // $${ and %%{ are a literal ${ and %{
				i += 3
			case (c == '$' || c == '%') && strings.HasPrefix(src[i+1:], "{"):
				m.out.WriteString(src[i : i+2])
				top.lit = false
				stack = append(stack, hclFrame{})
				i += 2
			case c == '\\' && i+1 < len(src) && src[i+1] != '\n':
				m.literal(top)
				i += 2
			default:
				m.literal(top)
				i++
			}
			continue
		}

		inInterp := len(stack) > 1
		switch {
		case c == ' ' || c == '\t' || c == '\r':
			m.out.WriteByte(c)
			i++
			continue
		case !inInterp && (c == '#' || (c == '/' && strings.HasPrefix(src[i:], "//"))):
			// Inside an interpolation a `#` is read as text, the way
			// hclStringEnd reads it, so the two agree on where a string ends.
			end := strings.IndexByte(src[i:], '\n')
			if end < 0 {
				end = len(src) - i
			}
			m.out.WriteString(src[i : i+end])
			i += end
			continue
		case !inInterp && c == '/' && strings.HasPrefix(src[i:], "/*"):
			end := strings.Index(src[i+2:], "*/")
			if end < 0 {
				m.out.WriteString(src[i:])
				return
			}
			m.out.WriteString(src[i : i+2+end+2])
			i += 2 + end + 2
			continue
		case c == '"':
			end := hclStringEnd(src, i)
			keep := !inInterp && (header ||
				(elemStart && len(brackets) > 0 && brackets[len(brackets)-1] == '{' && hclKeyFollows(src, end)))
			if keep {
				m.out.WriteString(src[i:end])
				i = end
			} else {
				m.out.WriteByte(c)
				stack = append(stack, hclFrame{str: true})
				i++
			}
			lineStart, elemStart = false, false
			continue
		case c == '<' && !inInterp && strings.HasPrefix(src[i:], "<<"):
			if tag, body, ok := hclHeredocOpen(src, i); ok {
				m.out.WriteString(src[i:body])
				i = m.heredoc(tag, body)
				lineStart, header, elemStart = true, false, true
				continue
			}
		case c >= '0' && c <= '9' && !hclInWord(src, i) && !hclIndex(src, i):
			m.out.WriteString(`"` + ValuePlaceholder + `"`)
			m.masked++
			i = hclNumberEnd(src, i)
			lineStart, header, elemStart = false, false, false
			continue
		case hclIdentStart(c):
			j := i + 1
			for j < len(src) && hclIdentByte(src[j]) {
				j++
			}
			m.out.WriteString(src[i:j])
			if lineStart && !inInterp {
				header = true
			}
			i = j
			lineStart, elemStart = false, false
			continue
		case c == '{' || c == '[' || c == '(':
			if inInterp {
				if c == '{' {
					top.depth++
				}
			} else {
				brackets = append(brackets, c)
			}
			m.out.WriteByte(c)
			i++
			lineStart, header, elemStart = false, false, true
			continue
		case c == '}' && inInterp && top.depth == 0:
			m.out.WriteByte(c)
			stack = stack[:len(stack)-1] // back into the template
			i++
			continue
		case c == '}' || c == ']' || c == ')':
			if inInterp {
				if c == '}' {
					top.depth--
				}
			} else if len(brackets) > 0 {
				brackets = brackets[:len(brackets)-1]
			}
			m.out.WriteByte(c)
			i++
			lineStart, header, elemStart = false, false, false
			continue
		case c == ',':
			m.out.WriteByte(c)
			i++
			lineStart, header, elemStart = false, false, true
			continue
		}
		m.out.WriteByte(c)
		i++
		lineStart, header, elemStart = false, false, false
	}
}

// literal writes the placeholder for a string frame's run of literal text,
// once per run.
func (m *hclMasker) literal(f *hclFrame) {
	if f.lit {
		return
	}
	f.lit = true
	m.out.WriteString(ValuePlaceholder)
	m.masked++
}

// heredoc masks the body of a heredoc that starts at body, keeps its
// terminator line, and returns the index after it. The body's lines stay lines:
// the first non-blank one carries the placeholder and the rest are left empty.
func (m *hclMasker) heredoc(tag string, body int) int {
	src := m.src
	first := true
	for pos := body; pos < len(src); {
		end := strings.IndexByte(src[pos:], '\n')
		next := len(src)
		if end >= 0 {
			end += pos
			next = end + 1
		} else {
			end = len(src)
		}
		line := src[pos:end]
		if strings.TrimSpace(line) == tag {
			m.out.WriteString(src[pos:next])
			return next
		}
		if first && strings.TrimSpace(line) != "" {
			m.out.WriteString(ValuePlaceholder)
			m.masked++
			first = false
		}
		if strings.HasSuffix(line, "\r") {
			m.out.WriteByte('\r')
		}
		if next > end {
			m.out.WriteByte('\n')
		}
		pos = next
	}
	return len(src)
}

// hclStringEnd returns the index just past the quoted template that opens
// at i. It follows the interpolations inside it, which may hold strings of
// their own. A template that does not close ends at its line.
func hclStringEnd(src string, i int) int {
	type level struct {
		str   bool
		depth int
	}
	stack := []level{{str: true}}
	for j := i + 1; j < len(src); j++ {
		c := src[j]
		if c == '\n' {
			return j
		}
		top := &stack[len(stack)-1]
		if top.str {
			switch {
			case c == '\\':
				j++
			case (c == '$' || c == '%') && strings.HasPrefix(src[j+1:], string(c)+"{"):
				j += 2
			case (c == '$' || c == '%') && strings.HasPrefix(src[j+1:], "{"):
				j++
				stack = append(stack, level{})
			case c == '"':
				stack = stack[:len(stack)-1]
				if len(stack) == 0 {
					return j + 1
				}
			}
			continue
		}
		switch c {
		case '"':
			stack = append(stack, level{str: true})
		case '{':
			top.depth++
		case '}':
			if top.depth == 0 {
				stack = stack[:len(stack)-1]
			} else {
				top.depth--
			}
		}
	}
	return len(src)
}

// hclKeyFollows reports an `=` (not `==` or `=>`) or a `:` after a string,
// which means the string was an object key.
func hclKeyFollows(src string, end int) bool {
	for end < len(src) && (src[end] == ' ' || src[end] == '\t') {
		end++
	}
	if end >= len(src) {
		return false
	}
	switch src[end] {
	case ':':
		return true
	case '=':
		return end+1 >= len(src) || (src[end+1] != '=' && src[end+1] != '>')
	}
	return false
}

// hclHeredocOpen reads a `<<TAG` or `<<-TAG` that ends its line. It returns
// the tag and the index where the body starts.
func hclHeredocOpen(src string, i int) (tag string, body int, ok bool) {
	j := i + 2
	if j < len(src) && src[j] == '-' {
		j++
	}
	start := j
	for j < len(src) && hclIdentByte(src[j]) && src[j] != '-' {
		j++
	}
	if j == start || j-start > 64 {
		return "", 0, false
	}
	tag = src[start:j]
	for j < len(src) && (src[j] == ' ' || src[j] == '\t' || src[j] == '\r') {
		j++
	}
	if j >= len(src) || src[j] != '\n' {
		return "", 0, false
	}
	return tag, j + 1, true
}

// hclInWord: a digit inside an identifier or a legacy traversal (`t3`,
// `gen_0`, `aws_instance.web.0`) is part of a name.
func hclInWord(src string, i int) bool {
	return i > 0 && (hclIdentByte(src[i-1]) || src[i-1] == '.')
}

// hclIndex: a number written as an index, `x[0]`, `f()[1]`, `"s"[0]`, is
// not a value.
func hclIndex(src string, i int) bool {
	j := i - 1
	for j >= 0 && (src[j] == ' ' || src[j] == '\t') {
		j--
	}
	if j < 1 || src[j] != '[' {
		return false
	}
	p := src[j-1]
	return hclIdentByte(p) || p == ']' || p == ')' || p == '"'
}

func hclNumberEnd(src string, i int) int {
	j := i
	for j < len(src) && src[j] >= '0' && src[j] <= '9' {
		j++
	}
	if j+1 < len(src) && src[j] == '.' && src[j+1] >= '0' && src[j+1] <= '9' {
		j++
		for j < len(src) && src[j] >= '0' && src[j] <= '9' {
			j++
		}
	}
	if j < len(src) && (src[j] == 'e' || src[j] == 'E') {
		k := j + 1
		if k < len(src) && (src[k] == '+' || src[k] == '-') {
			k++
		}
		if k < len(src) && src[k] >= '0' && src[k] <= '9' {
			for k < len(src) && src[k] >= '0' && src[k] <= '9' {
				k++
			}
			j = k
		}
	}
	return j
}

func hclIdentStart(c byte) bool {
	return c == '_' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

func hclIdentByte(c byte) bool {
	return hclIdentStart(c) || c == '-' || (c >= '0' && c <= '9')
}
```

In `internal/security/redact.go`, replace the first three lines of `RedactFile`'s body (lines 121-123):

```go
	if !IsSensitivePath(path) {
		// The value literals of a configuration language go first
		// (valuemask.go), so Redact sees only what is left: keys and code.
		// The masked literals are not Findings. They are values never kept,
		// not credentials found, and counting them would turn every .tf
		// file into a report of leaked secrets.
		masked, _ := MaskValues(path, content)
		return Redact(masked)
	}
```

In `internal/security/doc.go`, add one row to the concern list (after the `Detect / Redact` row, line 37):

```go
//	MaskValues         configuration languages — every value literal, by language
```

Append to `internal/security/fuzz_test.go`:

```go
// FuzzMaskHCLValues holds the masker to its two structural promises: every
// input line is an output line, and masking masked text changes nothing.
func FuzzMaskHCLValues(f *testing.F) {
	for _, s := range []string{
		terraformValues, "a = \"x${b}\"\n", "x = <<EOT\nv\nEOT\n", "0[0", `A 0"${#0}"0`,
		"k = { \"a\" = 1, b: \"c\" }\n", "v = \"$${raw}\"\n", "/* open\n", "s = \"unterminated\n",
	} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		out, _ := maskHCLValues(s)
		if strings.Count(out, "\n") != strings.Count(s, "\n") {
			t.Fatalf("line count changed: %q -> %q", s, out)
		}
		if again, _ := maskHCLValues(out); again != out {
			t.Fatalf("not idempotent: %q -> %q -> %q", s, out, again)
		}
	})
}

// FuzzMaskHCLPlantedValue plants a value after an `=` behind arbitrary text.
// The text may hold no quote, comment or heredoc marker, which could turn the
// planted line into a comment. The value must never survive.
func FuzzMaskHCLPlantedValue(f *testing.F) {
	f.Add("resource \"a\" \"b\" {\n", "hunter2")
	f.Add("x = [\n  {\n", "plainvalue9")
	f.Fuzz(func(t *testing.T, prefix, value string) {
		prefix = strings.Map(func(r rune) rune {
			if strings.ContainsRune("/#<\"\\", r) {
				return -1
			}
			return r
		}, prefix)
		value = strings.Map(func(r rune) rune {
			if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
				return r
			}
			return -1
		}, value)
		if len(value) < 6 || strings.Contains(prefix, value) {
			return
		}
		out, _ := maskHCLValues(prefix + "\nk = \"" + value + "\"\n")
		if strings.Contains(out, value) {
			t.Fatalf("value %q survived in %q", value, out)
		}
	})
}
```

Append to `internal/security/bench_test.go`:

```go
// BenchmarkMaskHCLValues runs over generated Terraform. The budget is
// >= 50 MB/s, a tenth of the cost of the Redact pass that already reads the
// same text (measured: 139 MB/s against Redact's 10 MB/s).
func BenchmarkMaskHCLValues(b *testing.B) {
	var sb strings.Builder
	for i := 0; sb.Len() < 1<<20; i++ {
		fmt.Fprintf(&sb, "resource \"null_resource\" \"gen_%d\" {\n  triggers = {\n    v = \"x%d\"\n    r = var.region\n  }\n}\n\n", i, i)
	}
	src := sb.String()
	b.SetBytes(int64(len(src)))
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		maskHCLValues(src)
	}
}
```

If `bench_test.go` does not already import `fmt` and `strings`, add them to its import block.

- [ ] **Step 4: Run it and see it pass.**

Run: `GOPROXY=off go test ./internal/security -count=1 && GOPROXY=off go test ./internal/security -run XXX -fuzz '^FuzzMaskHCLValues$' -fuzztime 30s -parallel 4 && GOPROXY=off go test ./internal/security -run XXX -fuzz '^FuzzMaskHCLPlantedValue$' -fuzztime 30s -parallel 4`

Expected: `ok` three times. The prototype ran 13 million executions with no failure.

Run: `GOPROXY=off go test ./internal/pipeline ./internal/cli -count=1 -p 2`

Expected: `ok`. Both FTS write paths already call `RedactFile`, so `search`, `context` and `explore` now serve masked text.

- [ ] **Step 5: Commit.**

```bash
git add internal/security/valuemask.go internal/security/hclmask.go internal/security/valuemask_test.go \
        internal/security/redact.go internal/security/doc.go internal/security/fuzz_test.go internal/security/bench_test.go
git commit -m "Mask HCL value literals before indexed text is stored or served"
```

---

## Task 3: Text read from disk is masked too, proven end to end

**Files:**
- Create: `internal/cli/terraform_values_test.go`
- Modify: `internal/mcp/repofile.go:157-160`, `internal/mcp/tools.go:1342`, `internal/mcp/skeleton.go:64`, `internal/cli/prune.go:3-11,75-91`, `internal/capability/dryrun/patch.go:3-12,87`
- Test: `internal/cli/terraform_values_test.go`, `internal/capability/dryrun/patch_test.go`

- [ ] **Step 1: Write the failing tests.** Create `internal/cli/terraform_values_test.go`:

```go
package cli

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const terraformValueModule = `variable "db" {
  sensitive = true
  default   = "hunter2-tfdefault"
}

locals {
  motd = "plain-local-value-77"
}

resource "aws_instance" "web" {
  user_data = <<-EOT
    echo heredoc-body-secret-55
  EOT
}

resource "aws_lambda_function" "fn" {
  environment {
    variables = {
      LAMBDA_ONLY_KEY = "lambda-value-abc"
    }
  }
}

resource "aws_ecs_task_definition" "svc" {
  container_definitions = jsonencode([{ name = "app", environment = [{ name = "ECS_PLAIN_KEY", value = "ecs-plain-value-xyz" }] }])
}

resource "kubernetes_deployment" "app" {
  spec {
    template {
      spec {
        container {
          env {
            name  = "K8S_ENV_KEY"
            value = "k8s-value-qqq"
          }
        }
      }
    }
  }
}
`

// terraformValueSecrets are the values in terraformValueModule. None is
// shaped like a credential, which is how every one of them reached the index
// on 90d7c8f.
var terraformValueSecrets = []string{
	"hunter2-tfdefault", "plain-local-value-77", "heredoc-body-secret-55",
	"lambda-value-abc", "ecs-plain-value-xyz", "k8s-value-qqq",
}

func terraformValueFixture(t *testing.T) string {
	t.Helper()
	root := isolate(t)
	for path, body := range map[string]string{
		"main.tf": terraformValueModule,
		"go.mod":  "module example.com/tfv\n\ngo 1.22\n",
		"app.go":  "package main\n\nimport \"os\"\n\nfunc main() { _ = os.Getenv(\"LAMBDA_ONLY_KEY\") }\n",
	} {
		if err := os.WriteFile(filepath.Join(root, path), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, args := range [][]string{{"init"}, {"index"}, {"resolve"}} {
		if out, err := run(t, root, args...); err != nil {
			t.Fatalf("%v: %v\n%s", args, err, out)
		}
	}
	return root
}

// TestTerraformValuesNeverReachTheIndexOrAnyOutput is the security test for
// G6. Every command that serves indexed text, reads a file from disk or
// reports configuration is run. The index files themselves are read as
// bytes, which covers every table and both FTS indexes.
func TestTerraformValuesNeverReachTheIndexOrAnyOutput(t *testing.T) {
	root := terraformValueFixture(t)
	for _, args := range [][]string{
		{"search", "hunter2"}, {"search", "lambda"}, {"--json", "search", "plain"},
		{"--json", "context", "lambda db password"}, {"context", "kubernetes deployment env"},
		{"explore", "aws_lambda_function.fn"}, {"--json", "explore", "var.db"},
		{"outline", "main.tf"}, {"--json", "outline", "main.tf"},
		{"infra"}, {"infra", "--keys", "--json"}, {"infra", "--disk", "--keys", "--json"},
		{"config", "--all", "--json"}, {"--json", "symbol", "var.db"},
		{"--json", "tool", "call", "outline", "path=main.tf"},
		{"--json", "tool", "call", "skeleton", "path=main.tf"},
	} {
		out, err := run(t, root, args...)
		if err != nil {
			t.Fatalf("%v: %v\n%s", args, err, out)
		}
		for _, v := range terraformValueSecrets {
			if strings.Contains(out, v) {
				t.Errorf("%v printed the value %q:\n%s", args, v, out)
			}
		}
	}
	for _, name := range []string{IndexFile, IndexFile + "-wal"} {
		b, err := os.ReadFile(filepath.Join(root, IndexDir, name))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		for _, v := range terraformValueSecrets {
			if bytes.Contains(b, []byte(v)) {
				t.Errorf("the index file %s holds the value %q", name, v)
			}
		}
	}
}
```

Append to `internal/capability/dryrun/patch_test.go`. Add `"encoding/json"`, `"strings"` and `"github.com/satyendrakumarsingh/graphlume/internal/security"` to its imports.

```go
// A dry run compares a definition's old line, read from the index, with its
// new one. The index holds masked text (security.RedactFile), so the new
// content must be read the same way. If it is not, a changed value reads as a
// changed signature, and the proposed value is printed in the report.
func TestAnalyzePatchComparesTerraformAsIndexed(t *testing.T) {
	ctx := context.Background()
	db, err := store.OpenMemory(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	reg := registry.New(db)
	run, err := reg.BeginRun(ctx, "fast", "")
	if err != nil {
		t.Fatal(err)
	}
	w, err := reg.NewWriter(ctx, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	const path = "infra/main.tf"
	fid, err := w.AddFile(ctx, &model.File{Path: path, Language: "hcl", ContentHash: "h1", ParseStatus: "ok"})
	if err != nil {
		t.Fatal(err)
	}
	indexed, _ := security.RedactFile(path, "locals {\n  token = \"old-value-1\"\n}\n")
	if err := w.IndexFileText(ctx, fid, path, indexed); err != nil {
		t.Fatal(err)
	}
	if _, err := w.AddSymbol(ctx, &model.Symbol{
		FileID: fid, Name: "local.token", FQN: path + ":local.token", Kind: model.KindConstant,
		Confidence: model.ConfidenceHigh, Source: model.SourceSourceCode,
		Range: model.Range{Start: model.Position{Line: 2}, End: model.Position{Line: 2}},
	}); err != nil {
		t.Fatal(err)
	}
	if err := w.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	if err := reg.CommitRun(ctx, run.ID); err != nil {
		t.Fatal(err)
	}

	rep, err := AnalyzePatch(ctx, reg, graph.New(db), run.ID, path, "locals {\n  token = \"new-value-2\"\n}\n")
	if err != nil {
		t.Fatalf("AnalyzePatch: %v", err)
	}
	blob, _ := json.Marshal(rep)
	if strings.Contains(string(blob), "new-value-2") {
		t.Errorf("the proposed value was printed: %s", blob)
	}
	for _, d := range rep.SymbolDiffs {
		if d.Name == "local.token" && d.Change == ChangeSymbolModified {
			t.Errorf("a changed value read as a changed signature: %+v", d)
		}
	}
}
```

- [ ] **Step 2: Run them and see them fail.**

Run: `GOPROXY=off go test ./internal/cli -run TestTerraformValuesNeverReachTheIndexOrAnyOutput -count=1`

Expected on 90d7c8f: `FAIL`, with `[search hunter2]`, `[--json context …]`, `[explore …]` and `[outline main.tf]` each printing a value, and `the index file index.db holds the value "hunter2-tfdefault"`.

After Task 2 the failures that remain are `[outline main.tf] printed the value "hunter2-tfdefault"`, `[--json outline main.tf]`, and the two `tool call` rows.

Run: `GOPROXY=off go test ./internal/capability/dryrun -run TestAnalyzePatchComparesTerraformAsIndexed -count=1`

Expected: `FAIL: the proposed value was printed` and `a changed value read as a changed signature`.

- [ ] **Step 3: Implement.** In `internal/mcp/repofile.go`, after `isSecretBearing` (line 160), add:

```go
// maskValues masks the value literals of text served from this file
// (security.MaskValues). Both names are tried, so a link named notes.txt that
// leads to a .tf file is masked as Terraform.
func (f repoFile) maskValues(text string) string {
	out, _ := security.MaskValues(f.Rel, text)
	if f.ResolvedRel != "" && f.ResolvedRel != f.Rel {
		out, _ = security.MaskValues(f.ResolvedRel, out)
	}
	return out
}
```

In `internal/mcp/tools.go` line 1342, replace `Excerpt: string(pruned),` with:

```go
				Excerpt: f.maskValues(string(pruned)),
```

In `internal/mcp/skeleton.go` line 64, replace `Excerpt: res.Content,` with:

```go
		Excerpt: f.maskValues(res.Content),
```

In `internal/cli/prune.go`, add `"github.com/satyendrakumarsingh/graphlume/internal/security"` to the imports. Replace lines 80-91 (from `if g.JSON {` through `return err`) with:

```go
			// Values are masked the way the index masks them: a pruned .tf
			// keeps its blocks and keys, and loses what they are set to.
			served, _ := security.MaskValues(filePath, string(pruned))
			if g.JSON {
				return emitJSON(cmd.OutOrStdout(), map[string]any{
					"path":             filePath,
					"original_bytes":   len(src),
					"pruned_bytes":     len(pruned),
					"saved_tokens_pct": fmt.Sprintf("%.1f%%", float64(len(src)-len(pruned))/float64(len(src))*100),
					"content":          served,
				})
			}

			_, err = fmt.Fprint(cmd.OutOrStdout(), served)
			return err
```

In `internal/capability/dryrun/patch.go`, add `"github.com/satyendrakumarsingh/graphlume/internal/security"` to the imports. Replace line 87 with:

```go
	// Signatures are read from the new content as the index holds the old:
	// masked (security.RedactFile). A value changed in a .tf is then not a
	// signature change, and no proposed value reaches the report.
	served, _ := security.RedactFile(normPath, newContent)
	contentLines := strings.Split(served, "\n")
```

- [ ] **Step 4: Run them and see them pass.**

Run: `GOPROXY=off go test ./internal/cli ./internal/capability/dryrun ./internal/mcp -count=1 -p 2`

Expected: `ok` for all three.

- [ ] **Step 5: Commit.**

```bash
git add internal/mcp/repofile.go internal/mcp/tools.go internal/mcp/skeleton.go internal/cli/prune.go \
        internal/capability/dryrun/patch.go internal/capability/dryrun/patch_test.go internal/cli/terraform_values_test.go
git commit -m "Mask Terraform values in outline, skeleton and dry-run output read from disk"
```

---

## Task 4: Terraform is read from its syntax tree, and units are named by address

**Files:**
- Create: `internal/parse/hclfacts.go`, `internal/parse/hclfacts_test.go`
- Modify:
  - `internal/parse/parse.go:200`, `internal/parse/generic.go:699`, `internal/parse/lang_hcl.go:241-255`;
  - `internal/analyze/infra/terraform.go` (whole file);
  - `internal/analyze/infra/infra.go:41-75,189-219,252-259,323,375-411`;
  - `internal/analyze/infra/infra_test.go:3-7,506-520`, `internal/analyze/infra/fuzz_test.go:111`;
  - `internal/pipeline/infra.go:64-87,169,284`, `internal/pipeline/pipeline.go:737-739`, `internal/pipeline/incremental.go:707-709`.
- Create (test): `internal/pipeline/terraform_units_test.go`
- Test: `internal/analyze/infra/infra_test.go`, `internal/parse/hclfacts_test.go`

- [ ] **Step 1: Write the failing tests.** Add `"reflect"` to the imports of `internal/analyze/infra/infra_test.go`, then append:

```go
// TestTerraformUnitsAreNamedByAddress reproduces D3. Units were named by their
// last label, and UnitFQN is path#name, so these six blocks collapsed onto
// three nodes. A security group appeared to configure an instance, and
// provider aws.west vanished into aws.
func TestTerraformUnitsAreNamedByAddress(t *testing.T) {
	src := `provider "aws" {
  region = "us-east-1"
}

provider "aws" {
  alias  = "west"
  region = "us-west-2"
}

resource "aws_instance" "web" {
  ami = "a"
}

resource "aws_security_group" "web" {
  name = "sg"
}

data "aws_ami" "web" {
  most_recent = true
}

module "web" {
  source = "./web"
}
`
	f, ok := Parse("main.tf", []byte(src))
	if !ok {
		t.Fatal(".tf not recognised")
	}
	want := []string{
		"provider provider.aws", "provider provider.aws.west",
		"resource:aws_instance aws_instance.web", "resource:aws_security_group aws_security_group.web",
		"data:aws_ami data.aws_ami.web", "module module.web",
	}
	if got := unitNames(f); !reflect.DeepEqual(got, want) {
		t.Errorf("units\n got %q\nwant %q", got, want)
	}
	seen := map[string]bool{}
	for _, u := range f.Units {
		fqn := UnitFQN(f.Path, u.Name)
		if seen[fqn] {
			t.Errorf("two units share the node %s", fqn)
		}
		seen[fqn] = true
	}
}

// A file the parser cannot finish keeps what it read whole. A header it could
// not finish is kept too, marked recovered, and the file is reported as read
// past syntax errors rather than as clean.
func TestTerraformWithSyntaxErrorsKeepsWhatItRead(t *testing.T) {
	src := "resource \"aws_instance\" \"ok_before\" {\n  ami = \"a\"\n}\n\n" +
		"resource \"aws_instance\" \"broken\" {\n  ami = \"x\n  tags = {{{\n"
	f, _ := Parse("broken.tf", []byte(src))
	want := []string{"resource:aws_instance aws_instance.ok_before", "resource:aws_instance aws_instance.broken"}
	if got := unitNames(f); !reflect.DeepEqual(got, want) {
		t.Fatalf("units %q, want %q", got, want)
	}
	if f.Units[0].Recovered || !f.Units[1].Recovered {
		t.Errorf("recovered flags: %+v", f.Units)
	}
	if !hasProblem(f, ReasonSyntaxErrors) {
		t.Errorf("a file read past syntax errors must say so: %+v", f.Problems)
	}
}
```

In `TestTerraform`, replace lines 506-520 (the `types` map and the two checks that use it) with this stricter check. It is the same blocks, asserted by full address and type:

```go
	want := []string{
		"provider provider.aws", "resource:aws_db_instance aws_db_instance.main",
		"resource:aws_iam_policy aws_iam_policy.app", "module module.network",
	}
	if got := unitNames(f); !reflect.DeepEqual(got, want) {
		t.Errorf("units %q, want %q (an output is not a deployed thing and must not pad the inventory)", got, want)
	}
```

Create `internal/parse/hclfacts_test.go`:

```go
package parse

import (
	"fmt"
	"reflect"
	"testing"
)

func TestTerraformFactsNameBlocksByAddress(t *testing.T) {
	res := parse(t, "main.tf", `provider "aws" {
  alias = "west"
}

resource "aws_instance" "web" {
}

variable "region" {
}

locals {
  a = 1
}
`)
	if res.Terraform == nil {
		t.Fatal("a .tf parse carries no Terraform facts")
	}
	var got []string
	for _, b := range res.Terraform.Blocks {
		got = append(got, fmt.Sprintf("%s:%d", b.Address(), b.Line))
	}
	want := []string{"provider.aws.west:1", "aws_instance.web:5", "var.region:8"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("blocks %q, want %q", got, want)
	}
	if res := parse(t, "build.pkr.hcl", "source \"amazon-ebs\" \"x\" {\n}\n"); res.Terraform != nil {
		t.Error("a Packer template is not Terraform")
	}
}
```

- [ ] **Step 2: Run them and see them fail.**

Run: `GOPROXY=off go test ./internal/analyze/infra -run 'TestTerraformUnitsAreNamedByAddress|TestTerraformWithSyntaxErrorsKeepsWhatItRead|TestTerraform$' -count=1`

Expected: a build failure, `f.Units[0].Recovered undefined` and `undefined: ReasonSyntaxErrors`, until Step 3.

To see D3 reproduced first, add `TestTerraformUnitsAreNamedByAddress` alone and run it on 90d7c8f:
- `FAIL: units got ["provider aws" "provider aws" "resource:aws_instance web" "resource:aws_security_group web" "data:aws_ami web" "module web"]`;
- `two units share the node unit:main.tf#web`.

- [ ] **Step 3: Implement.** Create `internal/parse/hclfacts.go`:

```go
package parse

import (
	"context"
	"strings"
	"sync"

	ts "github.com/odvcencio/gotreesitter"
)

// TerraformFacts is what one Terraform file declares for a deployment report.
// It is read from the file's syntax tree: the top-level blocks by their
// Terraform address. No field holds a value.
type TerraformFacts struct {
	Blocks []TerraformBlock
	// Truncated is true when maxTerraformBlocks stopped the reading.
	Truncated bool
}

// TerraformBlock is one labelled top-level block.
type TerraformBlock struct {
	Keyword string
	Labels  []string
	// Alias is a provider block's `alias`. It is the one attribute read,
	// because it is part of the provider's address, not a setting.
	Alias string
	Line  int
	// Recovered marks a header read from text the parser could not fit into
	// the grammar. The block is there, and its body was not read.
	Recovered bool
}

// Address is the block's Terraform address. It is the name the definition
// query gives the block's symbol (hclName): aws_instance.web,
// data.aws_ami.ubuntu, module.network, provider.aws.west, var.region.
func (b TerraformBlock) Address() string { return hclAddress(b.Keyword, b.Labels, b.Alias) }

// maxTerraformBlocks bounds one file's blocks. internal/analyze/infra bounds
// what it reports more tightly still.
const maxTerraformBlocks = 4000

// IsTerraformFile reports whether a path is a Terraform configuration file.
// It is the single rule, and internal/analyze/infra's classification calls it.
func IsTerraformFile(path string) bool {
	return strings.HasSuffix(strings.ToLower(path), ".tf")
}

type tfReader struct {
	lang  *ts.Language
	src   []byte
	facts *TerraformFacts
}

// readTerraformFacts walks a Terraform file's tree. It runs behind a panic
// barrier, because the tree was built from a file this project did not write.
func readTerraformFacts(root *ts.Node, lang *ts.Language, src []byte) (facts *TerraformFacts) {
	facts = &TerraformFacts{}
	defer func() {
		if recover() != nil {
			RecoveredPanics.Add(1)
			facts = &TerraformFacts{Truncated: true}
		}
	}()
	r := &tfReader{lang: lang, src: src, facts: facts}
	if r.typ(root) == "ERROR" {
		// A file the parser could not finish: what it read whole sits in a
		// body inside the ERROR root, and the header it could not finish
		// lies loose beside it.
		defer r.recoverHeaders(root)
	}
	body := r.child(root, "body")
	if body == nil {
		return facts
	}
	for _, n := range named(body) {
		switch r.typ(n) {
		case "ERROR":
			r.recoverHeaders(n)
			continue
		case "block":
		default:
			continue
		}
		if len(facts.Blocks) >= maxTerraformBlocks {
			facts.Truncated = true
			return facts
		}
		kw, labels := r.header(n)
		if kw == "" || len(labels) == 0 {
			continue // terraform, locals, moved: not addressable
		}
		inner := r.child(n, "body")
		b := TerraformBlock{Keyword: kw, Labels: labels, Line: line(n)}
		if kw == "provider" && inner != nil {
			if a := r.attr(inner, "alias"); a != nil {
				b.Alias, _ = r.literal(a)
			}
		}
		facts.Blocks = append(facts.Blocks, b)
	}
	return facts
}

func (r *tfReader) typ(n *ts.Node) string { return n.Type(r.lang) }

func line(n *ts.Node) int { return int(n.StartPoint().Row) + 1 }

// named returns n's named children, read once per node. gotreesitter's
// NamedChild(i) and NamedChildCount walk the child list from the start, so a
// loop over them is quadratic in a body of 16,000 blocks (measured: 0.6 s of
// a 2 MiB file's 7 s, against 76 ms this way).
func named(n *ts.Node) []*ts.Node {
	all := n.Children()
	out := make([]*ts.Node, 0, len(all))
	for _, c := range all {
		if c.IsNamed() {
			out = append(out, c)
		}
	}
	return out
}

// child returns n's first named child of type t.
func (r *tfReader) child(n *ts.Node, t string) *ts.Node {
	for _, c := range named(n) {
		if r.typ(c) == t {
			return c
		}
	}
	return nil
}

// header returns a block's keyword and labels.
func (r *tfReader) header(n *ts.Node) (string, []string) {
	var kw string
	var labels []string
	for _, c := range named(n) {
		switch r.typ(c) {
		case "identifier":
			if kw == "" {
				kw = c.Text(r.src)
			} else {
				labels = append(labels, c.Text(r.src))
			}
		case "string_lit":
			if s, ok := r.stringLit(c); ok {
				labels = append(labels, s)
			}
		case "block_start":
			return kw, labels
		}
	}
	return kw, labels
}

// attr returns the value expression of the attribute called name in body.
func (r *tfReader) attr(body *ts.Node, name string) *ts.Node {
	for _, c := range named(body) {
		if r.typ(c) != "attribute" {
			continue
		}
		if kv := named(c); len(kv) >= 2 && kv[0].Text(r.src) == name {
			return kv[1]
		}
	}
	return nil
}

// unwrap descends through the single-child wrappers an HCL expression is
// written in, down to the node that says what it is.
func (r *tfReader) unwrap(n *ts.Node) *ts.Node {
	for n != nil {
		switch r.typ(n) {
		case "expression", "literal_value", "collection_value", "template_expr", "variable_expr":
			kids := named(n)
			if len(kids) != 1 {
				return n
			}
			n = kids[0]
		default:
			return n
		}
	}
	return n
}

// literal returns the text of a string literal expression. It returns false
// for anything else: a reference, an interpolated template or a number.
func (r *tfReader) literal(expr *ts.Node) (string, bool) {
	n := r.unwrap(expr)
	if n == nil || r.typ(n) != "string_lit" {
		return "", false
	}
	return r.stringLit(n)
}

func (r *tfReader) stringLit(n *ts.Node) (string, bool) {
	var b strings.Builder
	for _, c := range named(n) {
		switch r.typ(c) {
		case "quoted_template_start", "quoted_template_end":
		case "template_literal":
			b.WriteString(c.Text(r.src))
		default:
			return "", false // an interpolation: not a literal
		}
	}
	return b.String(), true
}

// recoveredKeywords are the keywords a header is recovered for. A recovered
// header must name a block this reader would have read whole.
var recoveredKeywords = map[string]bool{
	"resource": true, "data": true, "module": true, "provider": true, "variable": true, "output": true,
}

// recoverHeaders reads the block headers the parser left loose in an ERROR
// node. `resource "t" "n" {` followed by text it could not fit becomes a
// keyword (wrapped in an ERROR), its labels and a block_start, side by side.
// Nothing past the `{` is read. Recovered headers follow the blocks read
// whole. They inject no env keys, so no index into Blocks shifts.
func (r *tfReader) recoverHeaders(n *ts.Node) {
	var (
		kw     string
		at     *ts.Node
		labels []string
	)
	reset := func() { kw, at, labels = "", nil, nil }
	for _, c := range named(n) {
		switch t := r.typ(c); {
		case t == "_whitespace" || t == "comment":
		case t == "identifier" || (t == "ERROR" && r.loneIdentifier(c)):
			reset()
			if w := c.Text(r.src); recoveredKeywords[w] {
				kw, at = w, c
			}
		case t == "string_lit" && kw != "":
			s, ok := r.stringLit(c)
			if !ok {
				reset()
				continue
			}
			labels = append(labels, s)
		case t == "block_start" && kw != "" && len(labels) > 0:
			if len(r.facts.Blocks) >= maxTerraformBlocks {
				r.facts.Truncated = true
				return
			}
			r.facts.Blocks = append(r.facts.Blocks, TerraformBlock{
				Keyword: kw, Labels: labels, Line: line(at), Recovered: true,
			})
			reset()
		default:
			reset()
		}
	}
}

// loneIdentifier is an ERROR node that wraps one identifier. That is how the
// parser leaves a block keyword whose block it could not finish.
func (r *tfReader) loneIdentifier(n *ts.Node) bool {
	kids := named(n)
	return len(kids) == 1 && r.typ(kids[0]) == "identifier"
}

// hclAddress names a top-level block the way Terraform refers to it. It is
// the one rule for symbol names (hclName) and deployment units.
func hclAddress(keyword string, labels []string, alias string) string {
	parts := make([]string, 0, len(labels)+2)
	switch keyword {
	case "resource":
		// The resource type is the first label, and is not a keyword.
	case "variable":
		parts = append(parts, "var")
	default:
		parts = append(parts, keyword)
	}
	parts = append(parts, labels...)
	if keyword == "provider" && alias != "" {
		parts = append(parts, alias)
	}
	return strings.Join(parts, ".")
}

var terraformRegistry = sync.OnceValue(func() Registry { return NewRegistry() })

// ReadTerraform parses one Terraform file for a caller that holds no parse
// result (graphlume infra --disk). The pipeline reads Result.Terraform from
// the parse it already made, so an index parses a .tf file once. The result
// is nil when no HCL grammar is compiled in.
func ReadTerraform(ctx context.Context, path string, src []byte) (*Result, error) {
	p := terraformRegistry().ForLanguage("hcl")
	if p == nil {
		return nil, nil
	}
	return p.Parse(ctx, path, src)
}
```

In `internal/parse/parse.go`, after `RecoveredByShape int` (line 200), add this field to `Result`:

```go
	// Terraform is what a .tf file declares for a deployment report: block
	// addresses and, later, injected env key names (hclfacts.go). It is nil for
	// every other file.
	Terraform *TerraformFacts
```

In `internal/parse/generic.go`, after `fixes := by.refineDefinitions(tree, src, path, tags)` (line 699), add:

```go
	// A Terraform file's deployment facts, read from the same tree before
	// it is dropped. See hclfacts.go.
	if by.entry.Name == "hcl" && IsTerraformFile(path) {
		res.Terraform = readTerraformFacts(tree.RootNode(), by.lang, src)
	}
```

In `internal/parse/lang_hcl.go`, replace lines 241-255 of `hclName` (from `switch keyword {` to the end of the function) with:

```go
	alias := ""
	if keyword == "provider" {
		if a := hclAlias.FindStringSubmatch(text); a != nil {
			alias = a[1]
		}
	}
	return hclAddress(keyword, labels, alias)
}
```

Replace `internal/analyze/infra/terraform.go` entirely with:

```go
package infra

import (
	"context"
	"fmt"
	"strings"

	"github.com/satyendrakumarsingh/graphlume/internal/parse"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// Terraform is read from its HCL syntax tree. That is the tree
// internal/parse builds for the file's symbols, and internal/parse/hclfacts.go
// reads it. In an index it is the same parse, and `infra --disk` makes one of
// its own (parse.ReadTerraform).
//
// Units are named by their Terraform address (aws_instance.web,
// provider.aws.west, module.network, data.aws_ami.ubuntu). That is what
// Terraform calls them and what the file's symbols are called. A label alone
// is not an identity: a resource and a security group may both be `web`, and
// two providers may both be `aws`.
//
// The facts carry block headers and a provider's alias. No attribute value is
// in them, and none can be, because no field holds one.

// KeySetTerraformVariables is the key-set type of a file's variable blocks.
const KeySetTerraformVariables = "terraform-variables"

func parseTerraform(path string, src []byte) File {
	res, err := parse.ReadTerraform(context.Background(), path, src)
	return terraformFile(path, res, err)
}

// terraformFile turns one parse of a .tf file into what the file declares.
func terraformFile(path string, res *parse.Result, err error) File {
	f := File{Path: path, Format: FormatTerraform}
	if err != nil {
		f.Problems = append(f.Problems, Problem{Reason: ReasonParseFailed, Detail: safe(err.Error())})
		return f
	}
	if res == nil || res.Terraform == nil {
		reason, detail := ReasonParseFailed, "no HCL syntax tree was built"
		if res != nil && res.Reason == model.ParseReasonTooLarge {
			reason = ReasonTooLarge
		}
		if res != nil && res.Err != nil {
			detail = res.Err.Error()
		}
		f.Problems = append(f.Problems, Problem{Reason: reason, Detail: safe(detail)})
		return f
	}
	switch res.Reason {
	case model.ParseReasonSyntaxErrors:
		f.Problems = append(f.Problems, Problem{
			Reason: ReasonSyntaxErrors, Line: res.FirstErrorLine,
			Detail: "read past syntax errors; blocks inside the unreadable text are missing",
		})
	case model.ParseReasonBudgetExceeded, model.ParseReasonStoppedEarly:
		detail := string(res.Reason)
		if res.Err != nil {
			detail = res.Err.Error()
		}
		f.Problems = append(f.Problems, Problem{Reason: ReasonLimit, Detail: safe(detail)})
	}

	vars := KeySet{Name: fileBase(path), Type: KeySetTerraformVariables}
	truncated := res.Terraform.Truncated
	for _, b := range res.Terraform.Blocks {
		switch b.Keyword {
		case "variable":
			if len(vars.Keys) >= maxKeys {
				truncated = true
				continue
			}
			if k, ok := newEnvKey(b.Labels[0], b.Line, SourceLiteral, ""); ok {
				if vars.Line == 0 {
					vars.Line = b.Line
				}
				vars.Keys = append(vars.Keys, k)
			}
		case "resource", "data", "module", "provider":
			if len(f.Units) >= maxUnits {
				truncated = true
				continue
			}
			name, ok := cleanName(b.Address())
			if !ok {
				continue
			}
			typ := b.Keyword
			if b.Keyword == "resource" || b.Keyword == "data" {
				typ += ":" + b.Labels[0]
			}
			f.Units = append(f.Units, Unit{Name: name, Type: typ, Line: b.Line, Recovered: b.Recovered})
		}
		// output, locals, terraform: not reported. An output is a value this
		// module publishes. locals and terraform are bookkeeping.
	}
	if truncated {
		f.Problems = append(f.Problems, Problem{
			Reason: ReasonLimit,
			Detail: fmt.Sprintf("stopped after %d units or %d variables", maxUnits, maxKeys),
		})
	}
	if len(vars.Keys) > 0 {
		f.KeySets = append(f.KeySets, vars)
	}
	return f
}

func fileBase(path string) string {
	base := strings.ReplaceAll(path, "\\", "/")
	if i := strings.LastIndex(base, "/"); i >= 0 {
		base = base[i+1:]
	}
	if name, ok := cleanName(base); ok {
		return name
	}
	return "variables"
}
```

In `internal/analyze/infra/infra.go`:
- Line 49: change the table row to `//	Terraform         resource, data, module and provider blocks by address; variable names`.
- Replace lines 58-64 (the paragraph beginning `Terraform is read with a bounded block scanner`) with:

```go
// Terraform is read from internal/parse's HCL syntax tree, the parse that
// gives the file its symbols, through TerraformFacts. The facts carry block
// headers and a provider's alias and nothing else: no attribute value is
// read into them. The text an index stores of a .tf file is masked by
// internal/security.MaskValues before it is stored.
```

- Replace line 66-67's `.tfvars, CloudFormation,` sentence with `// Kubernetes manifests written as JSON, CloudFormation, systemd units and CI definitions are not read; .tfvars and .tfstate are credentials files (internal/security) and are not read either.`
- Add `"github.com/satyendrakumarsingh/graphlume/internal/parse"` to the imports (line 74).
- In `Unit`, after `Final bool` (line 218), add:

```go
	// Recovered marks a unit read from a header the parser could not fit into
	// the grammar. It is declared, and nothing inside it was read. The index
	// keeps the mark as the unit symbol's confidence (medium).
	Recovered bool `json:"recovered,omitempty"`
```

- In the reasons block (lines 252-259), add:

```go
	ReasonSyntaxErrors  = "syntax_errors"
	ReasonParseFailed   = "parse_failed"
```

- In `classify`, line 323, replace `case strings.HasSuffix(base, ".tf"):` with `case parse.IsTerraformFile(base):`.
- Replace `Parse` (lines 375-411) with the following. The comment above `Parse` stays as it is.

```go
func Parse(path string, src []byte) (File, bool) { return parseFile(path, src, nil) }

// ParseParsed is Parse for a file internal/parse has already parsed. A
// Terraform file's facts are read from that parse (res.Terraform), not from
// a second one. Every other manifest is read from src exactly as Parse reads
// it.
func ParseParsed(path string, src []byte, res *parse.Result) (File, bool) {
	return parseFile(path, src, res)
}

func parseFile(path string, src []byte, parsed *parse.Result) (File, bool) {
	c := classify(path)
	if c == classNone || len(src) == 0 {
		return File{}, false
	}

	if len(src) > maxManifestBytes {
		// An oversized generic YAML is only reported if it looks like a
		// manifest. Reporting every large YAML in a repository as an unreadable
		// Kubernetes file would bury the ones that are.
		if c == classYAML && !looksKubernetes(src[:min(len(src), 1<<16)]) {
			return File{}, false
		}
		return File{
			Path: path, Format: formatOf(c),
			Problems: []Problem{{Reason: ReasonTooLarge}},
		}, true
	}

	switch c {
	case classDockerfile:
		return parseDockerfile(path, src), true
	case classTerraform:
		if parsed != nil {
			return terraformFile(path, parsed, nil), true
		}
		return parseTerraform(path, src), true
	case classCompose:
		return parseCompose(path, src), true
	case classHelmChart:
		return parseChart(path, src), true
	case classHelmValues:
		return parseValues(path, src), true
	case classHelmTemplate:
		return parseHelmTemplate(path, src), true
	case classYAML:
		return parseGenericYAML(path, src)
	}
	return File{}, false
}
```

In `internal/analyze/infra/fuzz_test.go`, replace line 111 with the lines below, and append the helper:

```go
		lines := strings.Count(src, "\n") + 1
		if file.Format == FormatTerraform {
			// A .tf file is read by internal/parse, which reads a lone
			// carriage return as a line break (normalizeLoneCR). Those are the
			// line numbers its symbols carry, so its units must carry them too.
			lines += loneCRs(src)
		}
```

```go
func loneCRs(s string) int {
	n := 0
	for i := 0; i < len(s); i++ {
		if s[i] == '\r' && (i+1 == len(s) || s[i+1] != '\n') {
			n++
		}
	}
	return n
}
```

In `internal/pipeline/infra.go`, a Terraform block becomes ONE node.
- Naming units by address alone would give every block a second symbol with the HCL definition's name (`aws_instance.web` as `class` and as `deployment_unit`).
- `resolveHCL` (`internal/resolve/infer/hcl.go:52-66`) would then find two candidates for every address and bind none.
- Measured on the prototype: `TestHCLResolution` recall fell from 20/20 to 12/20.
- `docs/verification/2026-11-12/G3.json` already recorded those duplicates as a defect.

So the unit row points at the definition the parser wrote. Only a recovered header, which has no definition, gets a `deployment_unit` node.

- Replace the head of the unit loop in `infraSymbols` (lines 64-68, through `FQN:  infra.UnitFQN(f.Path, u.Name),`) with:

```go
	for _, u := range f.Units {
		if unitIsDefinition(f, u) {
			// The parser has written this block's node; see unitNodeFQN.
			for _, k := range u.Env {
				add(configKeySymbol(k))
			}
			continue
		}
		add(model.Symbol{
			Kind: infra.KindUnit,
			Name: u.Name,
			FQN:  unitNodeFQN(f, u),
```

- Replace `Confidence: model.ConfidenceHigh,` at line 85 (in the same unit symbol) with `Confidence: unitConfidence(u),`.
- In `infraRows` line 169, use `SymbolID: symbolID(unitNodeFQN(f, u)),`.
- In `infraEdges` line 284, use `unitID := symbolID(unitNodeFQN(f, u))`. `depends_on` at line 314 keeps `infra.UnitFQN`, because it is Compose-only.
- Add:

```go
// unitIsDefinition reports a unit whose node the parser has already written.
// A Terraform block read whole is the definition internal/parse made for it,
// under the same address (parse.hclAddress).
func unitIsDefinition(f infra.File, u infra.Unit) bool {
	return f.Format == infra.FormatTerraform && !u.Recovered
}

// unitNodeFQN returns the node a unit is in the graph. A Terraform block is
// already a node, the definition the parser wrote for it, so the unit IS that
// node and not a second one of the same name. Two nodes would make every
// reference to the address ambiguous. A unit read from a header the parser
// could not finish has no definition. It gets a deployment_unit node of its
// own, as every other manifest's unit does.
func unitNodeFQN(f infra.File, u infra.Unit) string {
	if unitIsDefinition(f, u) {
		return model.DefaultFQN(f.Path, u.Name)
	}
	return infra.UnitFQN(f.Path, u.Name)
}

// unitConfidence is high for a unit the manifest states outright. A unit read
// from a header the parser could not finish (infra.Unit.Recovered) is medium:
// it is there, and nothing inside it was read.
func unitConfidence(u infra.Unit) model.Confidence {
	if u.Recovered {
		return model.ConfidenceMedium
	}
	return model.ConfidenceHigh
}
```

Create `internal/pipeline/terraform_units_test.go`:

```go
package pipeline

import (
	"context"
	"path/filepath"
	"testing"
)

// TestTerraformBlockIsOneNode covers D3 in the graph. A resource and a
// security group of one label are two units, and each unit row points at the
// block's own definition. There is no second node of the same name for
// resolution to trip on.
func TestTerraformBlockIsOneNode(t *testing.T) {
	root := t.TempDir()
	writeTree(t, root, map[string]string{
		"main.tf": "resource \"aws_instance\" \"web\" {\n}\n\nresource \"aws_security_group\" \"web\" {\n}\n",
	})
	reg, runID, _ := indexTree(t, root, filepath.Join(t.TempDir(), "index.db"))
	ctx := context.Background()
	syms, err := reg.Symbols(ctx, runID)
	if err != nil {
		t.Fatal(err)
	}
	ids := map[string][]int64{}
	for _, s := range syms {
		ids[s.Name] = append(ids[s.Name], s.ID)
	}
	report, err := reg.InfraReport(ctx, runID)
	if err != nil {
		t.Fatal(err)
	}
	units := map[string]int64{}
	for _, f := range report {
		for _, u := range f.Units {
			units[u.Name] = u.SymbolID
		}
	}
	for _, name := range []string{"aws_instance.web", "aws_security_group.web"} {
		if len(ids[name]) != 1 {
			t.Errorf("%s is %d nodes, want 1: %v", name, len(ids[name]), ids[name])
			continue
		}
		if units[name] != ids[name][0] {
			t.Errorf("unit %s points at symbol %d, want the definition %d (units %v)", name, units[name], ids[name][0], units)
		}
	}
}
```

On 90d7c8f this fails with `unit aws_instance.web points at symbol 0`, because the units are `web` and `web`, collapsed onto one `unit:main.tf#web` node.

In `internal/pipeline/pipeline.go`, replace lines 737-739 with:

```go
	if infra.Candidate(d.Path) {
		// A .tf file's deployment facts come from the tree the parse above
		// already built (res.Terraform), not from a second parse.
		facts.Infra, facts.HasInfra = infra.ParseParsed(d.Path, src, res)
	}
```

In `internal/pipeline/incremental.go`, replace lines 707-709 with the same block, using `relPath` in place of `d.Path`.

- [ ] **Step 4: Run them and see them pass.**

Run: `GOPROXY=off go test ./internal/analyze/infra ./internal/parse ./internal/pipeline -count=1 -p 2`

Expected: `ok` for all three, including `TestTerraformBlockIsOneNode`. `TestLanguageConformance/hcl`, `TestHCLReferencesAndModules` and `TestHCLResolution` keep passing (20/20 recall): `hclName` returns the same names through `hclAddress`, and no unit duplicates a definition.

Run: `GOPROXY=off go test ./internal/analyze/infra -run XXX -fuzz '^FuzzParse$' -fuzztime 60s -parallel 4 && GOPROXY=off go test ./internal/analyze/infra -run XXX -fuzz '^FuzzParseNeverEmitsValue$' -fuzztime 30s -parallel 4`

Expected: `ok`.

- [ ] **Step 5: Commit.**

```bash
git add internal/parse/hclfacts.go internal/parse/hclfacts_test.go internal/parse/parse.go internal/parse/generic.go \
        internal/parse/lang_hcl.go internal/analyze/infra internal/pipeline/infra.go internal/pipeline/pipeline.go \
        internal/pipeline/incremental.go internal/pipeline/terraform_units_test.go
git commit -m "Read Terraform deployment blocks from the HCL syntax tree, one node per address"
```

---

## Task 5: The config report counts the readers of every declaration

**Files:**
- Create: `internal/registry/configbind_test.go`
- Modify: `internal/registry/configdeps.go:212-231,254-351`
- Test: `internal/registry/configbind_test.go`

- [ ] **Step 1: Write the failing test.** Create `internal/registry/configbind_test.go`:

```go
package registry

import (
	"context"
	"database/sql"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// keySpec is one configuration key declaration for a binding test.
type keySpec struct {
	path, name, fqn string
	source          model.SourceType
	line            int
}

// stageKeys writes each declaration in a file of its own, through the real
// Writer, and returns their symbol ids by path.
func stageKeys(t *testing.T, r *Registry, runID int64, keys []keySpec) map[string]int64 {
	t.Helper()
	ctx := context.Background()
	w, err := r.NewWriter(ctx, runID)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = w.Close() }()
	ids := map[string]int64{}
	for _, k := range keys {
		fid, err := w.AddFile(ctx, &model.File{Path: k.path, ContentHash: "h-" + k.path, ParseStatus: "ok"})
		if err != nil {
			t.Fatal(err)
		}
		id, err := w.AddSymbol(ctx, &model.Symbol{
			Kind: model.KindConfiguration, Name: k.name, FQN: k.fqn, FileID: fid,
			Range:    model.Range{Start: model.Position{Line: k.line}, End: model.Position{Line: k.line}},
			Exported: true, Confidence: model.ConfidenceHigh, Source: k.source,
		})
		if err != nil {
			t.Fatal(err)
		}
		ids[k.path] = id
	}
	if err := w.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	return ids
}

// stageReads writes one source file with a function and the configuration
// reads it makes, as writeAnalysis does.
func stageReads(t *testing.T, r *Registry, runID int64, path string, reads [][2]string) {
	t.Helper()
	ctx := context.Background()
	w, err := r.NewWriter(ctx, runID)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = w.Close() }()
	fid, err := w.AddFile(ctx, &model.File{Path: path, Language: "go", ContentHash: "h-" + path, ParseStatus: "ok"})
	if err != nil {
		t.Fatal(err)
	}
	fn, err := w.AddSymbol(ctx, &model.Symbol{
		Kind: model.KindFunction, Name: "main", FQN: path + ":main", FileID: fid,
		Range:      model.Range{Start: model.Position{Line: 1}, End: model.Position{Line: 40}},
		Confidence: model.ConfidenceHigh, Source: model.SourceSourceCode,
	})
	if err != nil {
		t.Fatal(err)
	}
	for i, rd := range reads {
		if err := w.AddConfigUsage(ctx, fid, ConfigUsage{Key: rd[0], Mechanism: rd[1], SrcID: fn, Line: 2 + i}); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Flush(ctx); err != nil {
		t.Fatal(err)
	}
}

// boundTo is the declaration a read of key was bound to, 0 for none.
func boundTo(t *testing.T, r *Registry, runID int64, key string) int64 {
	t.Helper()
	var id sql.NullInt64
	if err := r.db.QueryRowContext(context.Background(),
		`SELECT bound_symbol_id FROM config_usages WHERE index_run_id = ? AND key_name = ?`,
		runID, key).Scan(&id); err != nil {
		t.Fatalf("read of %s: %v", key, err)
	}
	return id.Int64
}

func newBindRun(t *testing.T) (*Registry, int64) {
	t.Helper()
	r, _ := newTestRegistry(t)
	run, err := r.BeginRun(context.Background(), "auto", "rev")
	if err != nil {
		t.Fatal(err)
	}
	return r, run.ID
}

// TestConfigReportCountsReadersOfEveryDeclaration reproduces D2. With a key
// declared in two files, the report kept the LAST declaration by path. The
// binder binds a read to the FIRST, so the read was dropped, and the key was
// reported "declared and never read" while code read it.
func TestConfigReportCountsReadersOfEveryDeclaration(t *testing.T) {
	ctx := context.Background()
	r, run := newBindRun(t)
	stageKeys(t, r, run, []keySpec{
		{path: ".env", name: "DB_HOST", fqn: "config:DB_HOST", source: model.SourceSourceCode, line: 1},
		{path: "deploy/compose.yml", name: "DB_HOST", fqn: "config:DB_HOST", source: model.SourceConfig, line: 7},
	})
	stageReads(t, r, run, "main.go", [][2]string{{"DB_HOST", "env"}})
	if _, err := r.BindConfigUsages(ctx, run); err != nil {
		t.Fatal(err)
	}
	keys, err := r.ConfigReport(ctx, run)
	if err != nil {
		t.Fatal(err)
	}
	var got []ConfigKeyUsage
	for _, k := range keys {
		if k.Name == "DB_HOST" {
			got = append(got, k)
		}
	}
	if len(got) != 1 {
		t.Fatalf("DB_HOST reported %d times: %+v", len(got), got)
	}
	if got[0].Readers != 1 {
		t.Errorf("the read bound to .env's declaration was dropped: %+v", got[0])
	}
	if got[0].FilePath != ".env" || got[0].Line != 1 {
		t.Errorf("reported at %s:%d, want .env:1, the declaration a read binds to", got[0].FilePath, got[0].Line)
	}
	if got[0].Declarations != 2 {
		t.Errorf("declarations %d, want 2", got[0].Declarations)
	}
}
```

- [ ] **Step 2: Run it and see it fail.**

Run: `GOPROXY=off go test ./internal/registry -run TestConfigReportCountsReadersOfEveryDeclaration -count=1`

Expected: a build failure on `Declarations`. With that one assertion removed, 90d7c8f fails with `the read bound to .env's declaration was dropped: {… Readers:0 …}` and `reported at deploy/compose.yml:7`.

- [ ] **Step 3: Implement.** In `internal/registry/configdeps.go`, add a field to `ConfigKeyUsage`, after `Line int` (line 217):

```go
	// Declarations is how many files declare the key. FilePath and Line name
	// the first in the repository's path order, which is the one the binder
	// binds reads to. Readers counts the reads bound to any of them.
	Declarations int
```

Replace the declaration loop of `ConfigReport` (lines 269-292) and the `byID` block (lines 304-310) with one loop that records every declaration:

```go
	rows, err := r.db.QueryContext(ctx, `
		SELECT s.id, s.name, f.path, s.start_line
		  FROM symbols s JOIN files f ON f.id = s.file_id
		 WHERE s.index_run_id = ? AND s.kind = ?
		 ORDER BY f.path, s.start_line, s.id`, runID, string(model.KindConfiguration))
	if err != nil {
		return nil, fmt.Errorf("registry: config report: %w", err)
	}
	// byID maps EVERY declaration's symbol id to its key's entry. The binder
	// binds a read to one declaration of a name (the first in path order),
	// and an entry that knew only its own declaration lost the reads bound
	// to the others.
	byID := map[int64]*ConfigKeyUsage{}
	for rows.Next() {
		var (
			id         int64
			name, path string
			line       int
		)
		if err := rows.Scan(&id, &name, &path, &line); err != nil {
			_ = rows.Close()
			return nil, err
		}
		u, ok := out[name]
		if !ok {
			u = &ConfigKeyUsage{
				SymbolID: id, Name: name, FilePath: path, Line: line,
				Declared: true, Secret: isSecret(name),
			}
			out[name] = u
		}
		if u.ReadBy == "" {
			u.ReadBy = toolReader(path)
		}
		u.Declarations++
		byID[id] = u
	}
	_ = rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
```

Keep the `useRows` query and its loop (lines 294-343) as they are. `byID[boundID]` now finds every declaration.

- [ ] **Step 4: Run it and see it pass.**

Run: `GOPROXY=off go test ./internal/registry ./internal/cli -count=1 -p 2`

Expected: `ok`. `blindspot reads match the reports they replace` still holds, because undeclared rows carry `Declarations: 0` on both sides.

- [ ] **Step 5: Commit.**

```bash
git add internal/registry/configdeps.go internal/registry/configbind_test.go
git commit -m "Count config readers bound to every declaration of a key"
```

---

## Task 6: Terraform variables are their own namespace; TF_VAR_ is the bridge

**Files:**
- Create: `internal/pipeline/terraform_config_test.go`
- Modify:
  - `pkg/model/model.go:103`, `internal/analyze/analyze.go:390-392`;
  - `internal/pipeline/infra.go:92-96,101-120,218-233`;
  - `internal/registry/configdeps.go:35-107,212-231,254-351,364-392,567-577`;
  - `internal/cli/configdeps.go:98,111-113`, `internal/mcp/discovery.go:340-345,440`.
- Test: `internal/registry/configbind_test.go`, `internal/pipeline/terraform_config_test.go`

- [ ] **Step 1: Write the failing tests.** Append to `internal/registry/configbind_test.go`:

```go
// TestTerraformVariablesAreNotEnvironmentVariables reproduces D1. A Terraform
// input variable is set by a .tfvars, a -var flag or TF_VAR_<name>, and never
// by an environment variable of its own name. os.Getenv("region") and
// os.Getenv("REGION") both bound to variable "region" at high.
func TestTerraformVariablesAreNotEnvironmentVariables(t *testing.T) {
	ctx := context.Background()
	r, run := newBindRun(t)
	ids := stageKeys(t, r, run, []keySpec{
		{path: "variables.tf", name: "region", fqn: "tfvar:region", source: model.SourceConfig, line: 1},
	})
	stageReads(t, r, run, "app.go", [][2]string{
		{"region", "env"}, {"REGION", "env"}, {"TF_VAR_region", "env"},
		{"TF_VAR_REGION", "env"}, {"TF_VAR_x", "viper"},
	})
	if _, err := r.BindConfigUsages(ctx, run); err != nil {
		t.Fatal(err)
	}
	for key, want := range map[string]int64{
		"region": 0, "REGION": 0, "TF_VAR_REGION": 0, "TF_VAR_x": 0,
		// The one bridge: Terraform reads TF_VAR_region into var.region.
		"TF_VAR_region": ids["variables.tf"],
	} {
		if got := boundTo(t, r, run, key); got != want {
			t.Errorf("read of %s bound to %d, want %d", key, got, want)
		}
	}
}
```

Create `internal/pipeline/terraform_config_test.go`:

```go
package pipeline

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/registry"
)

// indexAndBind indexes a tree and binds its configuration reads, which is
// what `graphlume index` followed by `graphlume resolve` does
// (internal/cli/resolve.go calls BindConfigUsages; pipeline.Resolve does not).
func indexAndBind(t *testing.T, files map[string]string) (*registry.Registry, int64) {
	t.Helper()
	root := t.TempDir()
	writeTree(t, root, files)
	reg, runID, _ := indexTree(t, root, filepath.Join(t.TempDir(), "index.db"))
	if _, err := reg.BindConfigUsages(context.Background(), runID); err != nil {
		t.Fatal(err)
	}
	return reg, runID
}

func reportByName(t *testing.T, reg *registry.Registry, runID int64) map[string]registry.ConfigKeyUsage {
	t.Helper()
	keys, err := reg.ConfigReport(context.Background(), runID)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]registry.ConfigKeyUsage{}
	for _, k := range keys {
		out[k.DisplayName()] = k
	}
	return out
}

// The tf2 fixture the verification ran: Go reads region and REGION, and a
// module declares variable "region". End to end, the variable is var.region,
// and the two reads are reported as declared nowhere, which is true.
func TestTerraformVariableReadsAreNotEnvironmentReads(t *testing.T) {
	reg, runID := indexAndBind(t, map[string]string{
		"go.mod":       "module example.com/tf2\n\ngo 1.22\n",
		"app.go":       "package main\n\nimport \"os\"\n\nfunc main() {\n\t_ = os.Getenv(\"region\")\n\t_ = os.Getenv(\"REGION\")\n\t_ = os.Getenv(\"TF_VAR_region\")\n}\n",
		"variables.tf": "variable \"region\" {\n  default = \"us-east-1\"\n}\n",
	})
	got := reportByName(t, reg, runID)

	v, ok := got["var.region"]
	if !ok || v.Namespace != registry.ConfigNamespaceTerraform || v.Readers != 1 {
		t.Errorf("var.region: %+v (present %v), want the Terraform variable read once, by TF_VAR_region", v, ok)
	}
	for _, name := range []string{"region", "REGION"} {
		if k, ok := got[name]; !ok || k.Declared {
			t.Errorf("%s: %+v (present %v), want an undeclared environment read", name, k, ok)
		}
	}
}
```

- [ ] **Step 2: Run them and see them fail.**

Run: `GOPROXY=off go test ./internal/registry -run TestTerraformVariablesAreNotEnvironmentVariables -count=1`

Expected: `FAIL` with `read of region bound to 1, want 0`, `read of REGION bound to 1, want 0` and `read of TF_VAR_region bound to 0, want 1`.

Run: `GOPROXY=off go test ./internal/pipeline -run TestTerraformVariableReadsAreNotEnvironmentReads -count=1`

Expected: a build failure on `DisplayName` and `ConfigNamespaceTerraform` until Step 3.

- [ ] **Step 3: Implement.** In `pkg/model/model.go`, after the `EntityKind` const block (line 103), add:

```go
// TerraformVarFQNPrefix namespaces a Terraform input variable's configuration
// node. A Terraform variable is not an environment variable. Terraform sets it
// from a .tfvars, a -var flag or TF_VAR_<name>, so it must not share a node,
// or a binding, with an environment variable of the same name.
const TerraformVarFQNPrefix = "tfvar:"
```

In `internal/analyze/analyze.go`, after line 392, add:

```go
// TerraformVarFQN names a Terraform input variable's configuration node. It
// is case-sensitive, as Terraform's variable names are.
func TerraformVarFQN(name string) string { return model.TerraformVarFQNPrefix + name }
```

In `internal/pipeline/infra.go`:
- Replace the key-set loop of `infraSymbols` (lines 92-96) with:

```go
	for _, ks := range f.KeySets {
		for _, k := range ks.Keys {
			add(configKeySymbol(keySetKeyFQN(ks, k), k))
		}
	}
```

- Change both unit-env calls (in the `unitIsDefinition` branch Task 4 added, and after the unit symbol) to `add(configKeySymbol(analyze.ConfigFQN(k.Name), k))`.
- Replace `configKeySymbol` (lines 101-120) with:

```go
// configKeySymbol makes one key NAME a configuration node under fqn.
//
// An env key gets the same kind and FQN that internal/analyze/config gives a
// key declared in a .env. That is what lets registry.BindConfigUsages bind
// os.Getenv("DATABASE_URL") in source to the Deployment that supplies it. A
// Terraform variable gets its own namespace (keySetKeyFQN).
func configKeySymbol(fqn string, k infra.EnvKey) model.Symbol {
	return model.Symbol{
		Kind: model.KindConfiguration,
		Name: k.Name,
		FQN:  fqn,
		Range: model.Range{
			Start: model.Position{Line: k.Line},
			End:   model.Position{Line: k.Line},
		},
		Exported:   true,
		Confidence: model.ConfidenceHigh,
		Source:     model.SourceConfig,
	}
}

// keySetKeyFQN returns the configuration node a key-set key becomes. A
// Terraform input variable is its own namespace, and an os.Getenv of the same
// name does not bind to it.
func keySetKeyFQN(ks infra.KeySet, k infra.EnvKey) string {
	if ks.Type == infra.KeySetTerraformVariables {
		return analyze.TerraformVarFQN(k.Name)
	}
	return analyze.ConfigFQN(k.Name)
}
```

- In `infraRows`, line 224, replace `SymbolID:   symbolID(analyze.ConfigFQN(k.Name)),` with `SymbolID:   symbolID(keySetKeyFQN(ks, k)),`.

In `internal/registry/configdeps.go`:
- In `BindConfigUsages`, replace lines 38-41 (`keys, err := r.symbolsByName(...)`) with:

```go
	keys, err := r.configKeyIndex(ctx, runID)
	if err != nil {
		return st, err
	}
```

- Replace lines 70-77 and the edge's `Detail` at line 89 with:

```go
		keyID, detail, ok := keys.match(key, mechanism)
		if !ok {
			st.Unbound++
			bindings = append(bindings, accessBinding{id: id})
			continue
		}
		st.Bound++
		bindings = append(bindings, accessBinding{id: id, boundTo: keyID})
```

```go
				Detail:   detail,
```

- Add after `matchConfigKey`:

```go
// configKeyIndex is a run's declared configuration keys, split by how a read
// may reach them. In each map the first declaration of a name in the
// repository wins, in symbolsByName's order.
type configKeyIndex struct {
	// env holds every key that is not a Terraform variable, by exact name.
	env map[string]int64
	// tfvars holds Terraform input variables (model.TerraformVarFQNPrefix).
	tfvars map[string]int64
}

func (r *Registry) configKeyIndex(ctx context.Context, runID int64) (configKeyIndex, error) {
	ix := configKeyIndex{env: map[string]int64{}, tfvars: map[string]int64{}}
	rows, err := r.db.QueryContext(ctx, `
		SELECT s.id, s.name, s.fqn
		  FROM symbols s
		  JOIN files f ON f.id = s.file_id
		 WHERE s.index_run_id = ? AND s.kind = ?
		 ORDER BY s.name, f.path, s.start_line, s.start_col, s.id`, runID, string(model.KindConfiguration))
	if err != nil {
		return ix, fmt.Errorf("registry: read configuration keys: %w", err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var (
			id        int64
			name, fqn string
		)
		if err := rows.Scan(&id, &name, &fqn); err != nil {
			return ix, err
		}
		isTF := strings.HasPrefix(fqn, model.TerraformVarFQNPrefix)
		m := ix.env
		if isTF {
			m = ix.tfvars
		}
		if _, dup := m[name]; !dup {
			m[name] = id
		}
	}
	return ix, rows.Err()
}

// tfVarEnvPrefix is how Terraform reads an input variable from the process
// environment: TF_VAR_<name>, with the name exactly as declared.
const tfVarEnvPrefix = "TF_VAR_"

// match binds one read. A Terraform variable is reached only through
// TF_VAR_<name>, by an environment read, with the name exactly as declared.
// Every other key is reached as matchConfigKey reaches it.
func (ix configKeyIndex) match(key, mechanism string) (int64, string, bool) {
	if mechanism == "env" {
		if name, ok := strings.CutPrefix(key, tfVarEnvPrefix); ok {
			if id, ok := ix.tfvars[name]; ok {
				return id, "env lookup of Terraform variable var." + name, true
			}
		}
	}
	if id, ok := matchConfigKey(ix.env, key); ok {
		return id, mechanism + " lookup", true
	}
	return 0, "", false
}
```

- Add a field to `ConfigKeyUsage` (after `Declarations`), plus the namespace constant and the display method:

```go
	// Namespace is ConfigNamespaceTerraform for a Terraform input variable
	// and empty for every other key.
	Namespace string `json:"namespace,omitempty"`
```

```go
// ConfigNamespaceTerraform is the Namespace of a Terraform input variable.
const ConfigNamespaceTerraform = "tfvar"

// DisplayName is how a report names a key. A Terraform input variable is
// named by its Terraform address, var.<name>, so it never reads as an
// environment variable.
func (u ConfigKeyUsage) DisplayName() string {
	if u.Namespace == ConfigNamespaceTerraform {
		return "var." + u.Name
	}
	return u.Name
}
```

- In `ConfigReport`, select `s.fqn` too, and key entries by namespace and name. Replace the declaration loop from Task 5 with:

```go
	rows, err := r.db.QueryContext(ctx, `
		SELECT s.id, s.name, s.fqn, f.path, s.start_line
		  FROM symbols s JOIN files f ON f.id = s.file_id
		 WHERE s.index_run_id = ? AND s.kind = ?
		 ORDER BY f.path, s.start_line, s.id`, runID, string(model.KindConfiguration))
	if err != nil {
		return nil, fmt.Errorf("registry: config report: %w", err)
	}
	byID := map[int64]*ConfigKeyUsage{}
	for rows.Next() {
		var (
			id              int64
			name, fqn, path string
			line            int
		)
		if err := rows.Scan(&id, &name, &fqn, &path, &line); err != nil {
			_ = rows.Close()
			return nil, err
		}
		ns := ""
		if strings.HasPrefix(fqn, model.TerraformVarFQNPrefix) {
			ns = ConfigNamespaceTerraform
		}
		u, ok := out[ns+"\x00"+name]
		if !ok {
			u = &ConfigKeyUsage{
				SymbolID: id, Name: name, FilePath: path, Line: line, Namespace: ns,
				Declared: true, Secret: isSecret(name),
			}
			out[ns+"\x00"+name] = u
		}
		if u.ReadBy == "" {
			u.ReadBy = toolReader(path)
		}
		u.Declarations++
		byID[id] = u
	}
	_ = rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
```

- In the unbound-usage branch (lines 332-339), replace `out[key]` with `out["\x00"+key]` in both places. A read bound to nothing is an environment or application read, never a Terraform variable.
- In `UndeclaredConfigReads`, change the `NOT EXISTS` subquery (lines 372-374) to the following, and pass `model.TerraformVarFQNPrefix+"%"` after `string(model.KindConfiguration)`:

```go
		   AND NOT EXISTS (SELECT 1 FROM symbols s
		                    WHERE s.index_run_id = u.index_run_id
		                      AND s.name = u.key_name AND s.kind = ?
		                      AND s.fqn NOT LIKE ?)
```

- In `sortConfigKeys` (line 575), replace `return a.Name < b.Name` with:

```go
		if a.Name != b.Name {
			return a.Name < b.Name
		}
		return a.Namespace < b.Namespace
```

In `internal/cli/configdeps.go`, lines 98 and 113: replace `k.Name` with `k.DisplayName()` in both `Fprintf` calls.

In `internal/mcp/discovery.go`:
- Replace the body of the lookup loop (lines 341-344, `if strings.EqualFold(keys[i].Name, args.Key) { found = &keys[i]; break }`) with the following. An exact name wins over a case-folded one, so `var.region` and `region` are each found as themselves.

```go
		if keys[i].DisplayName() == args.Key {
			found = &keys[i]
			break
		}
		if found == nil && strings.EqualFold(keys[i].DisplayName(), args.Key) {
			found = &keys[i]
		}
```

- Line 440: `Name: k.DisplayName(),`. Line 418: `strings.ToLower(k.DisplayName())`.

- [ ] **Step 4: Run them and see them pass.**

Run: `GOPROXY=off go test ./internal/registry ./internal/pipeline ./internal/cli ./internal/mcp ./internal/analyze -count=1 -p 2`

Expected: `ok` for all five.

- [ ] **Step 5: Commit.**

```bash
git add pkg/model/model.go internal/analyze/analyze.go internal/pipeline/infra.go internal/pipeline/terraform_config_test.go \
        internal/registry/configdeps.go internal/registry/configbind_test.go internal/cli/configdeps.go internal/mcp/discovery.go
git commit -m "Give Terraform variables their own config namespace, bridged only by TF_VAR_"
```

No migration: every configuration row is run-scoped (`index_run_id`, `ON DELETE CASCADE`), and a build-version change marks every file dirty (`pipeline/incremental.go` `diffAgainst`). The first `graphlume index` under this build rewrites every node under the new FQN rule, and the masked FTS text of Task 2 is written the same way.

---

## Task 7: An environment read matches an environment declaration exactly

**Files:**
- Modify: `internal/analyze/config/config.go:97`, `internal/registry/configdeps.go` (`configKeyIndex`, `match`)
- Test: `internal/registry/configbind_test.go`

- [ ] **Step 1: Write the failing test.** Append to `internal/registry/configbind_test.go`:

```go
// TestEnvironmentReadsMatchEnvironmentDeclarationsExactly covers the second
// half of D1. An environment variable's name is case-sensitive on every Unix,
// so an env read reaches a .env or deployment-manifest key only by its exact
// name. The relaxed spellings (case, DATABASE_URL <-> database.url) stay where
// a framework defines them: from an env read to application configuration,
// and from a Spring or Viper read to anything.
func TestEnvironmentReadsMatchEnvironmentDeclarationsExactly(t *testing.T) {
	ctx := context.Background()
	r, run := newBindRun(t)
	ids := stageKeys(t, r, run, []keySpec{
		{path: ".env", name: "REGION", fqn: "config:REGION", source: model.SourceSourceCode, line: 1},
		{path: ".env.local", name: "SERVICE_NAME", fqn: "config:SERVICE_NAME", source: model.SourceSourceCode, line: 1},
		{path: "k8s/deploy.yaml", name: "LOG_LEVEL", fqn: "config:LOG_LEVEL", source: model.SourceConfig, line: 20},
		{path: "config/application.yml", name: "database.url", fqn: "config:database.url", source: model.SourceSourceCode, line: 3},
	})
	stageReads(t, r, run, "main.go", [][2]string{
		{"region", "env"}, {"log_level", "env"}, {"LOG_LEVEL", "env"},
		{"DATABASE_URL", "env"}, {"service.name", "spring-value"},
	})
	if _, err := r.BindConfigUsages(ctx, run); err != nil {
		t.Fatal(err)
	}
	for key, want := range map[string]int64{
		"region":       0,
		"log_level":    0,
		"LOG_LEVEL":    ids["k8s/deploy.yaml"],
		"DATABASE_URL": ids["config/application.yml"],
		"service.name": ids[".env.local"],
	} {
		if got := boundTo(t, r, run, key); got != want {
			t.Errorf("read of %s bound to %d, want %d", key, got, want)
		}
	}
}
```

- [ ] **Step 2: Run it and see it fail.**

Run: `GOPROXY=off go test ./internal/registry -run TestEnvironmentReadsMatchEnvironmentDeclarationsExactly -count=1`

Expected: `FAIL` with `read of region bound to 1, want 0` and `read of log_level bound to 3, want 0`.

- [ ] **Step 3: Implement.** In `internal/analyze/config/config.go`, after `IsConfigFile` (line 97), add:

```go
// IsEnvFile reports a dotenv file (.env, .env.local, .env.production). Its
// keys are environment variables, whose names are case-sensitive.
func IsEnvFile(path string) bool { return formatOf(path) == formatEnv }
```

In `internal/registry/configdeps.go`:
- Add `"github.com/satyendrakumarsingh/graphlume/internal/analyze/config"` to the imports.
- Add the field `appConfig map[string]int64` to `configKeyIndex`, with this comment: `// appConfig holds the keys declared in application configuration (YAML, JSON, TOML, .properties): the ones the relaxed spellings may reach from an env read.`
- In `configKeyIndex`, change the query's column list to `SELECT s.id, s.name, s.fqn, s.source, f.path`, declare `source, path string` beside `name, fqn`, scan them as `rows.Scan(&id, &name, &fqn, &source, &path)`, and initialise `appConfig: map[string]int64{}`. In the loop, after the `m[name] = id` block, add:

```go
		// A deployment manifest's key (source config) and a .env key are
		// environment variables; everything else declared is application
		// configuration.
		if !isTF && source != string(model.SourceConfig) && !config.IsEnvFile(path) {
			if _, dup := ix.appConfig[name]; !dup {
				ix.appConfig[name] = id
			}
		}
```
- Replace the tail of `match` (from `if id, ok := matchConfigKey(ix.env, key)` on) with:

```go
	if id, ok := ix.env[key]; ok {
		return id, mechanism + " lookup", true
	}
	// An environment variable is case-sensitive, so an env read reaches an
	// env-shaped declaration (a .env, a deployment manifest) only by the
	// exact name above. The relaxed spellings are for application
	// configuration, which Spring, Viper and dotenv map onto the environment.
	// A non-env read (spring-value, viper, config) may cross them to any key.
	relaxed := ix.env
	if mechanism == "env" {
		relaxed = ix.appConfig
	}
	if id, ok := matchConfigKey(relaxed, key); ok {
		return id, mechanism + " lookup", true
	}
	return 0, "", false
```

- Update `matchConfigKey`'s doc comment so it ends: `Applied to every key for a framework read, and to application configuration only for an environment read (configKeyIndex.match).`

- [ ] **Step 4: Run it and see it pass.**

Run: `GOPROXY=off go test ./internal/registry ./internal/cli ./internal/pipeline -count=1 -p 2`

Expected: `ok`. `TestConfigReportsBothMismatches` and the m9 fixture still pass, because their reads match their `.env` keys exactly.

- [ ] **Step 5: Commit.**

```bash
git add internal/analyze/config/config.go internal/registry/configdeps.go internal/registry/configbind_test.go
git commit -m "Match environment reads to environment declarations case-sensitively"
```

---

## Task 8: The env-var names a Terraform resource injects are read and joined

**Files:**
- Create: `internal/parse/hclenv.go`
- Modify:
  - `internal/parse/hclfacts.go` (`TerraformFacts`, the block loop);
  - `internal/analyze/infra/infra.go:116-129` (`EnvKey`);
  - `internal/analyze/infra/terraform.go` (`terraformFile`);
  - `internal/pipeline/infra.go` (`configKeySymbol`, `infraEdges`).
- Test: `internal/analyze/infra/infra_test.go`, `internal/pipeline/terraform_config_test.go`

Resource types and why each is read: each one hands the keys it names to a running process as environment variables.

| resource types | where the names are | form, confidence |
|---|---|---|
| `aws_lambda_function` | `environment { variables = { KEY = … } }` | map, high |
| `aws_ecs_task_definition` | `container_definitions = jsonencode([{ environment = [{ name = … }], secrets = [{ name = … }] }])` | jsonencode, medium |
| `aws_ecs_task_definition` | the same document as heredoc JSON | heredoc-json, medium |
| `kubernetes_{deployment,pod,stateful_set,daemonset,daemon_set,job,cron_job}` and their `_v1` forms | `container`/`init_container` → `env { name = … }` | env-block, high |
| `google_cloud_run_service`, `google_cloud_run_v2_service`, `google_cloud_run_v2_job` | `containers` → `env { name = … }` | env-block, high |
| `azurerm_{linux,windows}_web_app[_slot]`, `azurerm_{linux,windows}_function_app`, `azurerm_app_service`, `azurerm_function_app` | `app_settings = { KEY = … }`. App Service hands every app setting to the process as an env var | map, high |
| `azurerm_container_app` | `template { container { env { name = … } } }` | env-block, high |

The value of `secrets` (ECS), of `secret_key_ref` (Kubernetes, Cloud Run) or of `secret_name` (Azure Container Apps) marks the key `secret-ref`. The store's coordinates are not read. `file(...)`, `templatefile(...)` and interpolated heredocs are not rendered, so they yield no keys.

- [ ] **Step 1: Write the failing tests.** Append to `internal/analyze/infra/infra_test.go`:

```go
const terraformEnvSrc = `resource "aws_lambda_function" "fn" {
  environment {
    variables = {
      DB_PASSWORD  = "lambda-value-1"
      "QUOTED_KEY" = "lambda-value-2"
    }
  }
}

resource "aws_ecs_task_definition" "svc" {
  container_definitions = jsonencode([
    {
      environment = [{ name = "ECS_API_KEY", value = "ecs-value-1" }]
      secrets     = [{ name = "ECS_SECRET", valueFrom = "arn:aws:ssm:x" }]
    }
  ])
}

resource "aws_ecs_task_definition" "heredoc" {
  container_definitions = <<EOT
[{"environment": [{"name": "HD_KEY", "value": "heredoc-value-1"}]}]
EOT
}

resource "kubernetes_deployment" "app" {
  spec {
    template {
      spec {
        container {
          env {
            name  = "K8S_ENV_KEY"
            value = "k8s-value-1"
          }
          env {
            name = "K8S_SECRET_KEY"
            value_from {
              secret_key_ref {
                name = "creds"
                key  = "token"
              }
            }
          }
        }
      }
    }
  }
}

resource "google_cloud_run_service" "run" {
  template {
    spec {
      containers {
        env {
          name  = "RUN_KEY"
          value = "run-value-1"
        }
      }
    }
  }
}

resource "azurerm_linux_web_app" "web" {
  app_settings = {
    AZ_KEY = "az-value-1"
  }
}
`

// TestTerraformEnvironmentKeysAreRead reproduces the G6 gap. The resources
// that hand environment variables to what they run contributed no key at all.
func TestTerraformEnvironmentKeysAreRead(t *testing.T) {
	f, ok := Parse("main.tf", []byte(terraformEnvSrc))
	if !ok {
		t.Fatal(".tf not recognised")
	}
	got := map[string][]string{}
	for _, u := range f.Units {
		for _, k := range u.Env {
			got[u.Name] = append(got[u.Name], k.Name)
		}
	}
	want := map[string][]string{
		"aws_lambda_function.fn":          {"DB_PASSWORD", "QUOTED_KEY"},
		"aws_ecs_task_definition.svc":     {"ECS_API_KEY", "ECS_SECRET"},
		"aws_ecs_task_definition.heredoc": {"HD_KEY"},
		"kubernetes_deployment.app":       {"K8S_ENV_KEY", "K8S_SECRET_KEY"},
		"google_cloud_run_service.run":    {"RUN_KEY"},
		"azurerm_linux_web_app.web":       {"AZ_KEY"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("env keys\n got %v\nwant %v", got, want)
	}
	blob, _ := json.Marshal(f)
	for _, v := range []string{"lambda-value", "ecs-value", "heredoc-value", "k8s-value", "run-value", "az-value", "arn:aws", "creds"} {
		if strings.Contains(string(blob), v) {
			t.Errorf("a value reached the extractor's output: %q in %s", v, blob)
		}
	}
}

func TestTerraformEnvironmentKeysCarryConfidenceAndSource(t *testing.T) {
	f, _ := Parse("main.tf", []byte(terraformEnvSrc))
	keys := map[string]EnvKey{}
	for _, u := range f.Units {
		for _, k := range u.Env {
			keys[k.Name] = k
		}
	}
	for name, want := range map[string]struct {
		conf   model.Confidence
		from   EnvSource
		secret bool
	}{
		"QUOTED_KEY":     {model.ConfidenceHigh, SourceLiteral, false},
		"DB_PASSWORD":    {model.ConfidenceHigh, SourceLiteral, true}, // secret by name
		"ECS_API_KEY":    {model.ConfidenceMedium, SourceLiteral, true},
		"ECS_SECRET":     {model.ConfidenceMedium, SourceSecret, true},
		"HD_KEY":         {model.ConfidenceMedium, SourceLiteral, false},
		"K8S_SECRET_KEY": {model.ConfidenceHigh, SourceSecret, true},
		"RUN_KEY":        {model.ConfidenceHigh, SourceLiteral, false},
	} {
		k := keys[name]
		if effective(k) != want.conf || k.From != want.from || k.Secret != want.secret {
			t.Errorf("%s: %+v, want confidence %s from %s secret %v", name, k, want.conf, want.from, want.secret)
		}
	}
}

// effective is a key's confidence as the pipeline reads it: empty is high.
func effective(k EnvKey) model.Confidence {
	if k.Confidence == "" {
		return model.ConfidenceHigh
	}
	return k.Confidence
}
```

Add `"github.com/satyendrakumarsingh/graphlume/pkg/model"` to the imports of `infra_test.go`.

Append to `internal/pipeline/terraform_config_test.go`. Add `"github.com/satyendrakumarsingh/graphlume/pkg/model"` to its imports.

```go
// TestTerraformEnvStitchingDropsValues is the catalog's G6 acceptance test.
// os.Getenv("LAMBDA_ONLY_KEY") binds to the key the Lambda injects. The
// Lambda's block (its one node, see unitNodeFQN) is CONFIGURED_BY that key at
// high, the ECS block at medium, and no value is in any row.
func TestTerraformEnvStitchingDropsValues(t *testing.T) {
	reg, runID := indexAndBind(t, map[string]string{
		"go.mod": "module example.com/tfenv\n\ngo 1.22\n",
		"app.go": "package main\n\nimport \"os\"\n\nfunc main() {\n\t_ = os.Getenv(\"LAMBDA_ONLY_KEY\")\n}\n",
		"main.tf": "resource \"aws_lambda_function\" \"fn\" {\n  environment {\n    variables = {\n      LAMBDA_ONLY_KEY = \"lambda-value-abc\"\n    }\n  }\n}\n\n" +
			"resource \"aws_ecs_task_definition\" \"svc\" {\n  container_definitions = jsonencode([{ environment = [{ name = \"ECS_KEY\", value = \"ecs-value-xyz\" }] }])\n}\n",
	})
	ctx := context.Background()

	if k := reportByName(t, reg, runID)["LAMBDA_ONLY_KEY"]; !k.Declared || k.Readers != 1 {
		t.Errorf("LAMBDA_ONLY_KEY: %+v, want declared by the Lambda and read once", k)
	}
	syms, err := reg.Symbols(ctx, runID)
	if err != nil {
		t.Fatal(err)
	}
	fqn := map[int64]string{}
	for _, s := range syms {
		fqn[s.ID] = s.FQN
	}
	edges, err := reg.Edges(ctx, runID)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]model.Confidence{
		"main.tf:aws_lambda_function.fn -> config:LAMBDA_ONLY_KEY": model.ConfidenceHigh,
		"main.tf:aws_ecs_task_definition.svc -> config:ECS_KEY":    model.ConfidenceMedium,
	}
	for _, e := range edges {
		if e.Kind != model.EdgeConfigures {
			continue
		}
		k := fqn[e.SrcID] + " -> " + fqn[e.DstID]
		if c, ok := want[k]; ok {
			if e.Confidence != c {
				t.Errorf("%s at %s, want %s", k, e.Confidence, c)
			}
			delete(want, k)
		}
	}
	for k := range want {
		t.Errorf("missing edge %s", k)
	}
}
```

- [ ] **Step 2: Run them and see them fail.**

Run: `GOPROXY=off go test ./internal/analyze/infra -run 'TestTerraformEnvironmentKeys' -count=1`

Expected: `FAIL: env keys got map[] want map[aws_lambda_function.fn:[DB_PASSWORD QUOTED_KEY] …]`, and a build failure on `k.Confidence` until Step 3.

Run: `GOPROXY=off go test ./internal/pipeline -run TestTerraformEnvStitchingDropsValues -count=1`

Expected: `FAIL: LAMBDA_ONLY_KEY: {… Declared:false Readers:1}` and `missing edge main.tf:aws_lambda_function.fn -> config:LAMBDA_ONLY_KEY`.

- [ ] **Step 3: Implement.** In `internal/parse/hclfacts.go`:
- Add `EnvKeys []TerraformEnvKey` to `TerraformFacts`, after `Blocks`. Change `Truncated`'s comment to `maxTerraformBlocks or maxTerraformEnvKeys`.
- Replace `facts.Blocks = append(facts.Blocks, b)` in the block loop with:

```go
		facts.Blocks = append(facts.Blocks, b)
		if kw == "resource" && len(labels) == 2 && inner != nil {
			if read := envReaders[labels[0]]; read != nil {
				read(r, len(facts.Blocks)-1, inner)
			}
		}
```

Create `internal/parse/hclenv.go`:

```go
package parse

import (
	"encoding/json"
	"strings"

	ts "github.com/odvcencio/gotreesitter"

	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// The forms an environment key is read from. These are stable strings.
const (
	TerraformEnvMap         = "map"          // variables = { KEY = ... }, app_settings = { ... }
	TerraformEnvBlock       = "env-block"    // env { name = "KEY" }
	TerraformEnvJSONEncode  = "jsonencode"   // container_definitions = jsonencode([...])
	TerraformEnvHeredocJSON = "heredoc-json" // container_definitions = <<EOT [...] EOT
)

// TerraformEnvKey is the NAME of one environment variable a resource injects.
type TerraformEnvKey struct {
	// Block indexes TerraformFacts.Blocks: the resource that injects the key.
	Block int
	Name  string
	Line  int
	Form  string
	// FromSecret marks a key whose value the resource takes from a secret
	// store: ECS `secrets`, a Kubernetes or Cloud Run secret_key_ref, or an
	// Azure Container App secret_name. The store's coordinates are not read.
	FromSecret bool
	// Confidence is high for a key written as a literal map key or `name`.
	// It is medium for one read out of jsonencode(...) or heredoc JSON,
	// whose shape is the ECS API's and not Terraform's.
	Confidence model.Confidence
}

const (
	maxTerraformEnvKeys = 5000
	// maxEnvNesting bounds how deep a container's env blocks are looked for.
	// kubernetes_deployment nests them five deep.
	maxEnvNesting = 12
)

// envReader reads the env keys that one resource type injects.
type envReader func(r *tfReader, block int, body *ts.Node)

// envReaders lists the resource types whose environment is read. Each one
// hands the keys it names to a running process as environment variables.
var envReaders = map[string]envReader{
	"aws_lambda_function":     lambdaEnv,
	"aws_ecs_task_definition": ecsEnv,

	"kubernetes_deployment": containerEnv, "kubernetes_deployment_v1": containerEnv,
	"kubernetes_pod": containerEnv, "kubernetes_pod_v1": containerEnv,
	"kubernetes_stateful_set": containerEnv, "kubernetes_stateful_set_v1": containerEnv,
	"kubernetes_daemonset": containerEnv, "kubernetes_daemon_set_v1": containerEnv,
	"kubernetes_job": containerEnv, "kubernetes_job_v1": containerEnv,
	"kubernetes_cron_job": containerEnv, "kubernetes_cron_job_v1": containerEnv,

	"google_cloud_run_service": containerEnv, "google_cloud_run_v2_service": containerEnv,
	"google_cloud_run_v2_job": containerEnv,

	"azurerm_linux_web_app": appSettingsEnv, "azurerm_windows_web_app": appSettingsEnv,
	"azurerm_linux_web_app_slot": appSettingsEnv, "azurerm_windows_web_app_slot": appSettingsEnv,
	"azurerm_linux_function_app": appSettingsEnv, "azurerm_windows_function_app": appSettingsEnv,
	"azurerm_app_service": appSettingsEnv, "azurerm_function_app": appSettingsEnv,
	"azurerm_container_app": containerEnv,
}

// containerBlocks are the block names a container's env blocks sit in:
// Kubernetes `container`/`init_container`, Cloud Run `containers` and Azure
// Container Apps `container`.
var containerBlocks = map[string]bool{"container": true, "init_container": true, "containers": true}

// blocks calls fn for each block directly inside body.
func (r *tfReader) blocks(body *ts.Node, fn func(name string, b *ts.Node)) {
	for _, c := range named(body) {
		if r.typ(c) != "block" {
			continue
		}
		if kw, _ := r.header(c); kw != "" {
			fn(kw, c)
		}
	}
}

// objectKeys calls fn with each key of an object expression: a bare
// identifier or a literal string. It does not visit the values.
func (r *tfReader) objectKeys(expr *ts.Node, fn func(key string, at, value *ts.Node)) {
	obj := r.unwrap(expr)
	if obj == nil || r.typ(obj) != "object" {
		return
	}
	for _, el := range named(obj) {
		if r.typ(el) != "object_elem" {
			continue
		}
		kv := named(el)
		if len(kv) < 2 {
			continue
		}
		k := r.unwrap(kv[0])
		switch r.typ(k) {
		case "identifier":
			fn(k.Text(r.src), el, kv[1])
		case "string_lit":
			if s, ok := r.stringLit(k); ok {
				fn(s, el, kv[1])
			}
		}
	}
}

// objectAttr returns the value of the element called name in an object
// expression.
func (r *tfReader) objectAttr(expr *ts.Node, name string) *ts.Node {
	var out *ts.Node
	r.objectKeys(expr, func(key string, _, value *ts.Node) {
		if out == nil && key == name {
			out = value
		}
	})
	return out
}

// tupleItems calls fn with each element of a tuple expression.
func (r *tfReader) tupleItems(expr *ts.Node, fn func(*ts.Node)) {
	t := r.unwrap(expr)
	if t == nil || r.typ(t) != "tuple" {
		return
	}
	for _, c := range named(t) {
		if r.typ(c) == "expression" {
			fn(c)
		}
	}
}

func (r *tfReader) addEnv(block int, name string, at *ts.Node, form string, secret bool, c model.Confidence) {
	if name == "" {
		return
	}
	if len(r.facts.EnvKeys) >= maxTerraformEnvKeys {
		r.facts.Truncated = true
		return
	}
	r.facts.EnvKeys = append(r.facts.EnvKeys, TerraformEnvKey{
		Block: block, Name: name, Line: line(at), Form: form, FromSecret: secret, Confidence: c,
	})
}

// lambdaEnv reads environment { variables = { KEY = ... } }.
func lambdaEnv(r *tfReader, block int, body *ts.Node) {
	r.blocks(body, func(name string, b *ts.Node) {
		inner := r.child(b, "body")
		if name != "environment" || inner == nil {
			return
		}
		if vars := r.attr(inner, "variables"); vars != nil {
			r.objectKeys(vars, func(key string, at, _ *ts.Node) {
				r.addEnv(block, key, at, TerraformEnvMap, false, model.ConfidenceHigh)
			})
		}
	})
}

// appSettingsEnv reads app_settings = { KEY = ... }.
func appSettingsEnv(r *tfReader, block int, body *ts.Node) {
	if s := r.attr(body, "app_settings"); s != nil {
		r.objectKeys(s, func(key string, at, _ *ts.Node) {
			r.addEnv(block, key, at, TerraformEnvMap, false, model.ConfidenceHigh)
		})
	}
}

// containerEnv reads env { name = "KEY" } blocks inside a container block,
// at any depth up to maxEnvNesting.
func containerEnv(r *tfReader, block int, body *ts.Node) {
	var walk func(body *ts.Node, depth int)
	walk = func(body *ts.Node, depth int) {
		if depth > maxEnvNesting {
			return
		}
		r.blocks(body, func(name string, b *ts.Node) {
			inner := r.child(b, "body")
			if inner == nil {
				return
			}
			if !containerBlocks[name] {
				walk(inner, depth+1)
				return
			}
			r.blocks(inner, func(envName string, env *ts.Node) {
				envBody := r.child(env, "body")
				if envName != "env" || envBody == nil {
					return
				}
				nameExpr := r.attr(envBody, "name")
				if nameExpr == nil {
					return
				}
				if key, ok := r.literal(nameExpr); ok {
					r.addEnv(block, key, nameExpr, TerraformEnvBlock, r.fromSecret(envBody), model.ConfidenceHigh)
				}
			})
		})
	}
	walk(body, 0)
}

// fromSecret reports an env block whose value comes from a secret store.
func (r *tfReader) fromSecret(envBody *ts.Node) bool {
	if r.attr(envBody, "secret_name") != nil {
		return true // Azure Container Apps
	}
	found := false
	r.blocks(envBody, func(name string, b *ts.Node) {
		inner := r.child(b, "body")
		if inner == nil || (name != "value_from" && name != "value_source") {
			return
		}
		r.blocks(inner, func(ref string, _ *ts.Node) {
			if ref == "secret_key_ref" {
				found = true
			}
		})
	})
	return found
}

// ecsEnv reads container_definitions = jsonencode([{ environment = [{ name =
// "K" }], secrets = [{ name = "S" }] }]), or the same document as heredoc JSON.
func ecsEnv(r *tfReader, block int, body *ts.Node) {
	defs := r.attr(body, "container_definitions")
	if defs == nil {
		return
	}
	v := r.unwrap(defs)
	switch r.typ(v) {
	case "function_call":
		if fn := r.child(v, "identifier"); fn == nil || fn.Text(r.src) != "jsonencode" {
			return
		}
		args := r.child(v, "function_arguments")
		if args == nil {
			return
		}
		first := r.child(args, "expression")
		if first == nil {
			return
		}
		r.tupleItems(first, func(container *ts.Node) {
			for _, list := range []struct {
				name   string
				secret bool
			}{{"environment", false}, {"secrets", true}} {
				items := r.objectAttr(container, list.name)
				if items == nil {
					continue
				}
				r.tupleItems(items, func(item *ts.Node) {
					if n := r.objectAttr(item, "name"); n != nil {
						if key, ok := r.literal(n); ok {
							r.addEnv(block, key, n, TerraformEnvJSONEncode, list.secret, model.ConfidenceMedium)
						}
					}
				})
			}
		})
	case "heredoc_template":
		var text strings.Builder
		for _, c := range named(v) {
			switch r.typ(c) {
			case "template_literal":
				text.WriteString(c.Text(r.src))
			case "heredoc_start", "heredoc_identifier":
			default:
				return // an interpolated document is not JSON until Terraform renders it
			}
		}
		// Decoded into a type with no field a value fits in: encoding/json
		// skips every member the struct does not name.
		var containers []struct {
			Environment []struct{ Name string } `json:"environment"`
			Secrets     []struct{ Name string } `json:"secrets"`
		}
		if json.Unmarshal([]byte(text.String()), &containers) != nil {
			return
		}
		for _, c := range containers {
			for _, e := range c.Environment {
				r.addEnv(block, e.Name, defs, TerraformEnvHeredocJSON, false, model.ConfidenceMedium)
			}
			for _, s := range c.Secrets {
				r.addEnv(block, s.Name, defs, TerraformEnvHeredocJSON, true, model.ConfidenceMedium)
			}
		}
	}
}
```

In `internal/analyze/infra/infra.go`, add to `EnvKey` after `Secret bool` (line 128):

```go
	// Confidence is how the key was read, when that is less than certain: a
	// key out of a Terraform jsonencode(...) or heredoc document is medium.
	// It is empty for a key the manifest states outright, which is high.
	Confidence model.Confidence `json:"confidence,omitempty"`
```

Add `"github.com/satyendrakumarsingh/graphlume/pkg/model"` to `infra.go`'s imports.

In `internal/analyze/infra/terraform.go`'s `terraformFile`:
- Change `for _, b := range res.Terraform.Blocks {` to `for i, b := range res.Terraform.Blocks {`.
- Declare `unitOf := map[int]int{}` before that loop.
- In the unit case, set `unitOf[i] = len(f.Units)` immediately before `f.Units = append(f.Units, …)`.
- After the loop, add:

```go
	for _, e := range res.Terraform.EnvKeys {
		ui, ok := unitOf[e.Block]
		if !ok || len(f.Units[ui].Env) >= maxKeys {
			continue
		}
		from := SourceLiteral
		if e.FromSecret {
			from = SourceSecret
		}
		k, ok := newEnvKey(e.Name, e.Line, from, "")
		if !ok {
			continue
		}
		if e.Confidence != model.ConfidenceHigh {
			k.Confidence = e.Confidence
		}
		f.Units[ui].Env = append(f.Units[ui].Env, k)
	}
```

A high key keeps an empty `Confidence`: `omitempty` leaves the `--json` shape of every existing manifest unchanged. The test reads that through `effective`. Also update the package comment's table row in `infra.go` (line 49) to: `//	Terraform         resource, data, module and provider blocks by address; variable names; env-var names a Lambda, ECS task, Kubernetes workload, Cloud Run service or Azure app injects`.

In `internal/pipeline/infra.go`:
- In `configKeySymbol`, replace `Confidence: model.ConfidenceHigh,` with `Confidence: keyConfidence(k),`.
- In `infraEdges`, line 296, replace `Confidence: model.ConfidenceHigh,` with `Confidence: keyConfidence(k),`.
- Add:

```go
// keyConfidence is the confidence a key's node and edge carry: what the
// extractor said, or high, which every manifest key is when it says nothing.
func keyConfidence(k infra.EnvKey) model.Confidence {
	if k.Confidence != "" {
		return k.Confidence
	}
	return model.ConfidenceHigh
}
```

- [ ] **Step 4: Run them and see them pass.**

Run: `GOPROXY=off go test ./internal/parse ./internal/analyze/infra ./internal/pipeline ./internal/cli -count=1 -p 2`

Expected: `ok` for all four.

Run: `GOPROXY=off go test ./internal/analyze/infra -run XXX -fuzz '^FuzzParse$' -fuzztime 60s -parallel 4 && GOPROXY=off go test ./internal/pipeline -run XXX -fuzz '^FuzzInfraPersistenceValue$' -fuzztime 60s -parallel 4 && GOPROXY=off go test ./internal/pipeline -run XXX -fuzz '^FuzzInfraPersistenceShape$' -fuzztime 60s -parallel 4`

Expected: `ok` twice.

- [ ] **Step 5: Commit.**

```bash
git add internal/parse/hclfacts.go internal/parse/hclenv.go internal/analyze/infra internal/pipeline/infra.go \
        internal/pipeline/terraform_config_test.go
git commit -m "Read the env-var names Terraform resources inject and join them to their readers"
```

---

## Task 9: The index view and the disk view agree on Terraform files

**Files:**
- Modify: `internal/analyze/infra/infra.go` (helpers), `internal/analyze/infra/kubernetes.go:378`, `internal/analyze/infra/compose.go:49-58`, `internal/cli/infra.go:483,514-525`
- Test: `internal/cli/infra_test.go`

- [ ] **Step 1: Write the failing test.** Append to `internal/cli/infra_test.go`:

```go
// TestInfraIndexAndDiskAgreeOnTerraform covers the minor defect. A file of
// variables only printed `[]` from the index and `[terraform]` from disk. A
// variable named like a password made the index label the whole variable set
// sensitive, which the disk view does not. One repository gave two truths.
func TestInfraIndexAndDiskAgreeOnTerraform(t *testing.T) {
	root := isolate(t)
	for path, body := range map[string]string{
		"main.tf":             "variable \"db_password\" {\n  sensitive = true\n}\n\nresource \"aws_instance\" \"web\" {\n}\n",
		"modules/net/main.tf": "variable \"cidr\" {\n}\n",
	} {
		full := filepath.Join(root, filepath.FromSlash(path))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, args := range [][]string{{"init"}, {"index"}} {
		if out, err := run(t, root, args...); err != nil {
			t.Fatalf("%v: %v\n%s", args, err, out)
		}
	}
	disk, err := runInfra(t, root, "--disk")
	if err != nil {
		t.Fatal(err)
	}
	indexed, err := runInfra(t, root)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"modules/net/main.tf  [terraform]", "\nmain.tf  [terraform]"} {
		for view, out := range map[string]string{"index": indexed, "disk": disk} {
			if !strings.Contains(out, want) {
				t.Errorf("%s view lacks %q:\n%s", view, want, out)
			}
		}
	}
	if strings.Contains(indexed, "(sensitive)") != strings.Contains(disk, "(sensitive)") {
		t.Errorf("the two views disagree on a key set's sensitivity:\nindex:\n%s\ndisk:\n%s", indexed, disk)
	}
}
```

- [ ] **Step 2: Run it and see it fail.**

Run: `GOPROXY=off go test ./internal/cli -run TestInfraIndexAndDiskAgreeOnTerraform -count=1`

Expected: `FAIL: index view lacks "modules/net/main.tf  [terraform]"` and `the two views disagree on a key set's sensitivity`.

- [ ] **Step 3: Implement.** Append to `internal/analyze/infra/infra.go`:

```go
// KeySetFormat returns the manifest family a key-set type comes from. It is
// for a reader that holds the type and not the file: the index stores formats
// on units, so a file of key sets alone (a variables.tf, a ConfigMap, a
// values.yaml) is known by its sets.
func KeySetFormat(typ string) Format {
	switch typ {
	case KeySetTerraformVariables:
		return FormatTerraform
	case "helm-values":
		return FormatHelm
	case "compose-secret", "compose-config":
		return FormatCompose
	case "Secret", "ConfigMap":
		return FormatKubernetes
	}
	return ""
}

// SecretKeySet reports a key-set type whose values are credentials by
// construction. It is the one rule that the extractor writes by and the
// index reads back. A key whose NAME says credential is marked on the key
// (EnvKey.Secret) and does not make its set a Secret.
func SecretKeySet(typ string) bool { return typ == "Secret" || typ == "compose-secret" }
```

- In `internal/analyze/infra/kubernetes.go:378`, replace `Secret: kind == "Secret"` with `Secret: SecretKeySet(kind)`.
- In `internal/analyze/infra/compose.go`, drop the `secret bool` field from the section table (lines 46-50) and set `Secret: SecretKeySet(section.typ)` at line 58.

In `internal/cli/infra.go`, replace lines 514-526 (the `for _, ks := range r.KeySets` loop) with:

```go
		for _, ks := range r.KeySets {
			set := infra.KeySet{Name: ks.Name, Type: ks.Type, Line: ks.Line, Secret: infra.SecretKeySet(ks.Type)}
			for _, k := range ks.Keys {
				set.Keys = append(set.Keys, infra.EnvKey{
					Name: k.Name, Line: k.Line, From: infra.EnvSource(k.From),
					Ref: k.Ref, Secret: k.Secret,
				})
			}
			f.KeySets = append(f.KeySets, set)
			if f.Format == "" {
				f.Format = infra.KeySetFormat(ks.Type)
			}
		}
```

- [ ] **Step 4: Run it and see it pass.**

Run: `GOPROXY=off go test ./internal/cli ./internal/analyze/infra -count=1 -p 2`

Expected: `ok`. `TestInfraNeverPrintsAValue` and `TestKubernetes` still pass, and a Kubernetes Secret is still a secret set.

- [ ] **Step 5: Commit.**

```bash
git add internal/analyze/infra/infra.go internal/analyze/infra/kubernetes.go internal/analyze/infra/compose.go \
        internal/cli/infra.go internal/cli/infra_test.go
git commit -m "Make the indexed infra report agree with the disk scan on format and secret key sets"
```

---

## Task 10: The HCL query states each shape once

**Files:**
- Modify: `internal/parse/lang_hcl.go:79-127,193-209`
- Test: `internal/parse/hclfacts_test.go`

Measured root cause, profiled on the built binary with `--pprof cpu|heap`:
- An 8 MiB generated `.tf` (64,000 resources) took 32-40 s on this machine and peaked at 1.98-2.06 GB RSS.
- 57% of CPU went to garbage collection.
- 3.2 GB of the 5.9 GB allocated came from the definitions-and-references query (`Query.Execute` → `matchChildStepsAllWithReader`). The tree itself took 1.9 GB.
- The query has 13 patterns, and each one walks the whole tree. Patterns that matched nothing still allocated 35-111 MiB each per 2 MiB of source.

A prototype of this task, run on a 2 MiB file:
- query allocation fell from 813 MiB to 275 MiB, while the tree stays at 406 MiB;
- a full `Parse` fell from 1302 MiB to 750 MiB;
- peak RSS of `graphlume index` fell from 828-843 MB to 703-726 MB.

`TestLanguageConformance/hcl`, `TestHCLReferencesAndModules` and `TestHCLResolution` passed unchanged.

What remains is the tree. A 2 MiB file holds 410 MiB live, about 200 bytes per source byte. That is a property of gotreesitter's node arena, and the reason behind owner decision 3.

- [ ] **Step 1: Write the failing test.** Append to `internal/parse/hclfacts_test.go`. Add `"runtime"`, `"strings"` and `ts "github.com/odvcencio/gotreesitter"` to its imports.

```go
func hclAllocated(f func()) uint64 {
	var a, b runtime.MemStats
	runtime.ReadMemStats(&a)
	f()
	runtime.ReadMemStats(&b)
	return b.TotalAlloc - a.TotalAlloc
}

// TestHCLDefinitionQueryAllocatesLessThanItsTree is the perf budget for the
// HCL query: it may allocate no more than the tree it reads allocated. On
// 90d7c8f it allocated 2.5x on this module (145 MiB against 57 MiB; 2.0x on
// the 2 MiB module profiled), and the collector spent 57% of an 8 MiB index's
// CPU on that garbage. With the consolidated query it is 0.88x.
func TestHCLDefinitionQueryAllocatesLessThanItsTree(t *testing.T) {
	var b strings.Builder
	for i := 0; b.Len() < 256<<10; i++ {
		fmt.Fprintf(&b, "resource \"null_resource\" \"gen_%d\" {\n  triggers = {\n    v = \"x\"\n    r = var.region\n  }\n}\n\n", i)
	}
	src := []byte(b.String())
	gp, ok := NewRegistry().ForFile("gen.tf").(*genericParser)
	if !ok {
		t.Fatal("no generic HCL parser")
	}
	var tree *ts.Tree
	treeBytes := hclAllocated(func() { tree, _ = ts.NewParser(gp.lang).Parse(src) })
	defer tree.Release()
	queryBytes := hclAllocated(func() { _, _, _ = gp.tagTree(tree, src) })
	if queryBytes > treeBytes {
		t.Errorf("the HCL query allocated %d MiB reading a tree of %d MiB; the budget is 1.0x",
			queryBytes>>20, treeBytes>>20)
	}
}
```

- [ ] **Step 2: Run it and see it fail.**

Run: `GOPROXY=off go test ./internal/parse -run TestHCLDefinitionQueryAllocatesLessThanItsTree -count=1`

Expected: `FAIL: the HCL query allocated 145 MiB reading a tree of 57 MiB; the budget is 1.0x` (measured on 90d7c8f's query).

- [ ] **Step 3: Implement.** In `internal/parse/lang_hcl.go`, replace `hclReferences` and `hclReferenceNames` (lines 79-127) with:

```go
const hclReferences = `
(expression (variable_expr (identifier)) . (get_attr (identifier) @name)) @reference.hclexpr
(attribute . (identifier) @_a . (expression (variable_expr (identifier) @name)) (#eq? @_a "provider")) @reference.hclprovider
(config_file (body (attribute . (identifier) @name) @reference.hcltfvar))
`

// hclReferenceNames gives each tag the kind and the address that the
// definition query and the resolver work with. It reads them back from the
// source around the captured name.
//
// The query states each shape once (see hclDefinitions), and the kind and
// address are derived here. Every pattern walks the whole tree and allocates
// as it goes. The five definition and seven reference patterns this replaces
// allocated twice what the tree itself did (measured: 813 MiB for a 2 MiB
// file whose tree is 406). The tag kinds written are the ones those patterns
// wrote, so nothing downstream changes.
func hclReferenceNames(src []byte, tags []ts.Tag) []ts.Tag {
	out := make([]ts.Tag, 0, len(tags))
	for _, t := range tags {
		switch t.Kind {
		case "definition.class":
			kind, ok := hclDefinitionKind(src, t)
			if !ok {
				continue
			}
			t.Kind = kind
			out = append(out, t)
		case "reference.hclexpr":
			out = append(out, hclTraversals(src, t)...)
		case "reference.hclprovider":
			if alias := hclWordAfter(src, int(t.NameRange.EndByte)); alias != "" {
				t.Kind = "reference.hclprovider2"
				t.Name = "provider." + t.Name + "." + alias
			} else {
				t.Kind = "reference.hclprovider1"
				t.Name = "provider." + t.Name
			}
			out = append(out, t)
		case "reference.hcltfvar":
			t.Name = "var." + t.Name
			out = append(out, t)
		default:
			out = append(out, t)
		}
	}
	return out
}

// hclDefinitionKind returns the kind of a labelled top-level block, from its
// keyword.
func hclDefinitionKind(src []byte, t ts.Tag) (string, bool) {
	start := int(t.Range.StartByte)
	end := start
	for end < len(src) && hclIdentChar(src[end]) {
		end++
	}
	switch string(src[start:end]) {
	case "module", "provider":
		return "definition.package", true
	case "variable":
		return "definition.variable", true
	case "output":
		return "definition.constant", true
	case "locals", "":
		return "", false
	}
	return "definition.class", true // resource, data and every other keyword
}

// hclTraversals reads the addresses a traversal `head.name[.next]` names.
// var.x, local.x, module.x and a resource address (a head with an
// underscore) are named by their first step. data.t.n and module.x.output
// are named by two.
func hclTraversals(src []byte, t ts.Tag) []ts.Tag {
	start := int(t.NameRange.StartByte)
	head := hclWordBefore(src, start)
	if head == "" {
		return nil
	}
	headStart := start - 1 - len(head)
	var out []ts.Tag
	if head == "var" || head == "local" || head == "module" || strings.Contains(head, "_") {
		one := t
		one.Kind = "reference.hcl1"
		one.Name = string(src[headStart:t.NameRange.EndByte])
		one.NameRange.StartByte = uint32(headStart)
		out = append(out, one)
	}
	if head == "data" || head == "module" {
		if next := hclWordAfter(src, int(t.NameRange.EndByte)); next != "" {
			two := t
			two.Kind = "reference.hcl2"
			end := int(t.NameRange.EndByte) + 1 + len(next)
			two.Name = string(src[headStart:end])
			two.NameRange.StartByte = uint32(headStart)
			two.NameRange.EndByte = uint32(end)
			out = append(out, two)
		}
	}
	return out
}

// hclWordAfter returns the identifier that follows a `.` at pos.
func hclWordAfter(src []byte, pos int) string {
	if pos >= len(src) || src[pos] != '.' {
		return ""
	}
	j := pos + 1
	for j < len(src) && hclIdentChar(src[j]) {
		j++
	}
	return string(src[pos+1 : j])
}
```

Replace `hclLabelled`, `hclPattern` and `hclDefinitions` (lines 193-209) with:

```go
// hclDefinitions are the two shapes a definition takes. The first is a
// labelled block at the top of the file, captured as a class and given its
// kind by its keyword in hclReferenceNames. The second is an entry of a
// top-level locals block.
var hclDefinitions = `(config_file (body (block . (identifier) . [(string_lit) (identifier)] (block_start)) @name @definition.class))
(config_file (body (block . (identifier) @_kw . (block_start) (body (attribute) @name @definition.constant)) (#eq? @_kw "locals")))`
```

Update the package comment block at lines 52-78 so it describes one traversal pattern read back by `hclTraversals`. The address table it shows stays as it is.

- [ ] **Step 4: Run it and see it pass.**

Run: `GOPROXY=off go test ./internal/parse -run 'TestHCLDefinitionQueryAllocatesLessThanItsTree|TestLanguageConformance|TestHCLReferencesAndModules|TestFixtureExtraction|TestTerraformFacts' -count=1 && GOPROXY=off go test ./internal/pipeline -run TestHCLResolution -count=1`

Expected: `ok` twice. Measured on the prototype: 49 MiB against 56 MiB, 0.88x.

- [ ] **Step 5: Commit.**

```bash
git add internal/parse/lang_hcl.go internal/parse/hclfacts_test.go
git commit -m "State each HCL query shape once and derive kinds and addresses from the source"
```

---

## Task 11: Help text and docs say what is true

**Files:**
- Modify:
  - `internal/cli/infra.go:80-82`, `internal/cli/configdeps.go:41-42,66-70`;
  - `internal/mcp/tools.go:498-500`, `internal/mcp/discovery.go:351-355,456-458,463`;
  - `docs/reference/mcp-tools.md:274`, `docs/CLI.md:1527-1531,1934-1936`, `docs/reference/cli.md` (regenerated);
  - `docs/user-manual.md:1124-1135,1200-1205`, `docs/troubleshooting.md:710-714`, `docs/operations/troubleshooting.md:698-702`, `docs/guides/cli-output-guide.md:1182-1183`;
  - `llms-full.txt` (regenerated).
- Test: `internal/mcp/docs_reference_test.go` (existing), `internal/cli` docs-sync tests (existing)

This text was true before and is false now:
- "Terraform is read as block headers only, never attribute values" (infra help and docs);
- "Kubernetes, Helm, Terraform and CI definitions are not read" (config help, the MCP config tool, discovery notes and docs).

Deployment manifests became configuration keys before this workstream. Terraform does now.

Migration 0001's comment ("Terraform attribute values, which the extractor never reads: it scans block HEADERS only") is left as it is. Migrations are checksummed, and the statement's substance still holds, because no value is stored.

- [ ] **Step 1: Write the failing check.**

Run: `grep -rn "block headers only\|Terraform and CI definitions are not\|Terraform or CI is reported\|Terraform and CI files are not" internal/cli/*.go internal/mcp/*.go docs llms-full.txt | grep -v _test`

Expected: 13 lines, the ones listed in **Files** above.

- [ ] **Step 2: Confirm the check is the failing state.** Every hit is a statement the code no longer makes true, and the step passes only when the grep prints nothing.

- [ ] **Step 3: Implement.**
- In `internal/cli/infra.go`, replace lines 80-82 with:

```
Terraform is read from its HCL syntax tree: resource, data, module and provider
blocks by their Terraform address, variable names, and the NAMES of the
environment variables a Lambda, ECS task, Kubernetes workload, Cloud Run
service or Azure app injects. Values are not read, and the text the index
stores of a .tf file has every value masked; .tfvars and .tfstate files are
never indexed at all.
```

- In `internal/cli/configdeps.go`, replace lines 41-42 with:

```
Declarations are read from .env, YAML, JSON, TOML and .properties files, from
deployment manifests (Compose, Kubernetes, Helm values) and from Terraform:
its variables, shown as var.<name>, and the environment keys its resources
inject. A Terraform variable is reached only through TF_VAR_<name>. An
environment read matches an environment declaration by its exact name; the
relaxed spellings (DATABASE_URL and database.url) apply to application
configuration. CI definitions are NOT read.
```

  In the no-keys message (lines 66-70), use the same coverage statement in one sentence: `Declarations are read from .env, YAML, JSON, TOML and .properties files, deployment manifests and Terraform; usage from os.Getenv, @Value, process.env and similar lookups. CI definitions are not read — that is a coverage limit, not a finding about your code.`
- In `internal/mcp/tools.go:498-500` and `docs/reference/mcp-tools.md:274`, change the identical sentence to:

```
Declarations are read from .env, YAML, JSON, TOML and .properties files, from Compose, Kubernetes and Helm manifests, and from Terraform (variables as var.<name>, reached only through TF_VAR_<name>, and the environment keys its resources inject) — CI definitions are not, so a key set only there reports as undeclared even though it works in production, which is a coverage limit, not a finding.
```

- In `internal/mcp/discovery.go:353-355` and `:457-458`, replace "Kubernetes, Helm, Terraform and CI definitions are not read" with "CI definitions are not read". At `:463`, replace "Kubernetes, Helm, Terraform or CI" with "CI".
- In `docs/CLI.md:1530-1531`, `docs/troubleshooting.md:711-714`, `docs/operations/troubleshooting.md:699-702` and `docs/guides/cli-output-guide.md:1182-1183`, write the config coverage statement from `configdeps.go` above.
- In `docs/CLI.md:1936` and `docs/user-manual.md:1204`, write the Terraform sentence from `infra.go` above.
- In `docs/user-manual.md:1133-1135`, replace the "Not read: Kubernetes manifests, Helm values, Terraform…" paragraph with:

```
Deployment manifests and Terraform are read as declarations too: a Compose or
Kubernetes env key is the same key a `.env` declares, and a Terraform variable
is `var.<name>`, reached only through `TF_VAR_<name>`. An environment read
matches an environment declaration only by its exact name, because environment
variables are case-sensitive. CI definitions are not read.
```

- Then regenerate: `sh scripts/sync-cli-reference.sh && sh scripts/gen-llms-full.sh`.

- [ ] **Step 4: Run the check and the docs tests.**

Run: `grep -rn "block headers only\|Terraform and CI definitions are not\|Terraform or CI is reported\|Terraform and CI files are not" internal/cli/*.go internal/mcp/*.go docs llms-full.txt | grep -v _test`

Expected: no output.

Run: `GOPROXY=off go test ./internal/mcp -run 'TestToolReference' -count=1 && GOPROXY=off go test ./internal/cli -run 'Docs|Reference|Guide' -count=1`

Expected: `ok` twice.

- [ ] **Step 5: Commit.**

```bash
git add internal/cli/infra.go internal/cli/configdeps.go internal/mcp/tools.go internal/mcp/discovery.go \
        docs/CLI.md docs/reference/cli.md docs/reference/mcp-tools.md docs/user-manual.md docs/troubleshooting.md \
        docs/operations/troubleshooting.md docs/guides/cli-output-guide.md llms-full.txt
git commit -m "Describe Terraform and configuration coverage as it now is"
```

---

## Task 12: CHANGELOG

**Files:**
- Modify: `CHANGELOG.md` (under `## [Unreleased]`, after the `### Semantic search (opt-in)` block)

- [ ] **Step 1: Write the failing check.** Run `grep -n "### Terraform and configuration keys" CHANGELOG.md`. Expected: no output.
- [ ] **Step 2: Confirm the check is the failing state.** The section is absent. Everything after 1.0.0 ships as 1.1.0, so it belongs under `[Unreleased]`.
- [ ] **Step 3: Implement.** Insert:

```markdown
### Terraform and configuration keys
- **No Terraform value is stored or printed.** Every string, heredoc and number on the right of `=` in a `.tf`, `.tofu` or `.hcl` file is masked before its text is indexed. This covers `search`, `context`, `explore` and `export`. It also covers what is read from disk: `outline`, `skeleton` and `dryrun`. Keys, block headers and references stay. `terraform.tfstate` and `*.tfstate.backup` are now suppressed whole, like `.tfvars`. Re-run `graphlume index` to rewrite an existing index.
- **Terraform variables are their own kind of key.** They are listed as `var.<name>` and no longer bind `os.Getenv("<name>")`. A read of `TF_VAR_<name>` binds to them.
- **An environment read matches an environment declaration exactly.** `os.Getenv("region")` no longer binds a `.env` `REGION`. Spring and Viper reads, and env reads of application configuration (`DATABASE_URL` and `database.url`), keep the relaxed spellings.
- **The env-var names a Terraform resource injects are keys,** joined to the code that reads them: Lambda `environment.variables`, ECS `container_definitions` (from `jsonencode` and from heredoc JSON, at medium), Kubernetes and Cloud Run `env` blocks, and Azure `app_settings` and Container App `env`. Names only.
- `graphlume infra` names Terraform units by address (`aws_instance.web`, `provider.aws.west`), so two blocks with one label are no longer one node. Each unit is the block's own definition in the graph, not a second node of the same name. The units are read from the HCL syntax tree: a file with syntax errors keeps the blocks before the error, marks a header it could not finish as recovered, and is listed as read past syntax errors.
- `graphlume config` counts the readers of a key declared in several files, where it used to drop those bound to all but one.
- The indexed `infra` report gives a file of variables only its format, and labels a key set sensitive the way `--disk` does.
- Indexing a large `.tf` allocates 42% less (the HCL query states each shape once). Peak memory on a 2 MiB generated module falls from about 840 MB to about 720 MB. An 8 MiB module, which needs a raised `index.max_file_bytes`, still costs about 2 GB, because the syntax tree alone is that size.
```

- [ ] **Step 4: Run the check.** Run `grep -n "### Terraform and configuration keys" CHANGELOG.md`. Expected: one line, within `[Unreleased]`.
- [ ] **Step 5: Commit.**

```bash
git add CHANGELOG.md
git commit -m "Changelog: Terraform values, namespaces and env-key joins"
```

---

## Task 13: Verification

**Files:** none changed. Fix at the root and re-run if any step fails.

Touched packages: `./internal/security ./internal/parse ./internal/analyze ./internal/analyze/config ./internal/analyze/infra ./internal/pipeline ./internal/registry ./internal/cli ./internal/mcp ./internal/capability/dryrun ./pkg/model`. The commands below call this list `$PKGS`.

- [ ] **Step 1: Race tests.**

Run: `nice -n 10 env GOPROXY=off GOFLAGS=-mod=mod go test -race -count=1 -p 2 $PKGS`

Expected: `ok` for every package.

- [ ] **Step 2: Windows vet and test compile.**

Run: `GOOS=windows go vet $PKGS && for p in $PKGS; do GOOS=windows go test -c -o /dev/null $p || exit 1; done`

Expected: no output and exit 0.

- [ ] **Step 3: Format, vet, lint.**

Run: `gofmt -l internal pkg && go vet $PKGS && golangci-lint run $PKGS`

Expected: no output from `gofmt`, `go vet` clean, `golangci-lint` reporting `0 issues.` (`.golangci.yml` is v2 config).

- [ ] **Step 4: Fuzz the new and changed parsers.**

Run:

```bash
GOPROXY=off go test ./internal/security -run XXX -fuzz '^FuzzMaskHCLValues$' -fuzztime 60s -parallel 4
GOPROXY=off go test ./internal/security -run XXX -fuzz '^FuzzMaskHCLPlantedValue$' -fuzztime 60s -parallel 4
GOPROXY=off go test ./internal/security -run XXX -fuzz '^FuzzRedact$' -fuzztime 30s -parallel 4
GOPROXY=off go test ./internal/analyze/infra -run XXX -fuzz '^FuzzParse$' -fuzztime 90s -parallel 4
GOPROXY=off go test ./internal/analyze/infra -run XXX -fuzz '^FuzzParseNeverEmitsValue$' -fuzztime 60s -parallel 4
GOPROXY=off go test ./internal/pipeline -run XXX -fuzz '^FuzzInfraPersistenceValue$' -fuzztime 60s -parallel 4
GOPROXY=off go test ./internal/pipeline -run XXX -fuzz '^FuzzInfraPersistenceShape$' -fuzztime 60s -parallel 4
```

Expected: each ends `ok`.

`-parallel 4` keeps the fuzz workers inside a loaded machine's memory, because each worker parses HCL with tree-sitter. With 14 workers during planning, a worker that was killed was reported as "hung or terminated unexpectedly while minimizing", and the input it saved passed when run alone with `-run`. Re-run any saved input with `-run 'FuzzX/<id>'` to tell a real crash from a lost worker before acting on it.

- [ ] **Step 5: End to end with the built binary.** Build with `CGO_ENABLED=0 go build -o /tmp/gl ./cmd/graphlume`. Re-run every originally failing case on the verification fixtures. Copy `…/scratchpad/verify/analyzers/tf` and `tf2` to fresh directories, then run `graphlume init && graphlume index && graphlume resolve` in each.

| case | command (fixture) | expected now |
|---|---|---|
| D-SECRET search | `search hunter2` (tf) | `No files match "hunter2".` |
| D-SECRET excerpts | `--json context lambda_db_password` (tf) | no `hunter2`, `lambda-value-abc` or `k8s-value-qqq` in the output |
| D-SECRET explore | `explore aws_lambda_function.fn` (tf) | the excerpt shows `LAMBDA_ONLY_KEY = "[REDACTED:value]"` |
| D-SECRET outline | `outline main.tf` (tf) | `default = "[REDACTED:value]"` |
| D-SECRET tables | `grep -c hunter2 .graphlume/index.db*` (tf) | `0` for every file |
| D-SECRET tfstate | add `terraform.tfstate` with `{"x":"stateleak-zq81"}`, re-index, `search stateleak` | no match |
| D1 | `config --all --json` (tf2) | `region` with `"namespace":"tfvar"` and `Readers: 0`; `region` and `REGION` undeclared env reads |
| D2 | `config --all` (tf: `.env` and `main.tf` declare `region`) | `region` from `.env` with its reader counted, and `var.region` declared at `main.tf:14` as a separate row |
| D3 | `infra` (tf) | `aws_instance.web` and `aws_security_group.web` on separate rows; `provider.aws` and `provider.aws.west` on separate rows |
| GAP | `infra --keys` (tf) | `aws_lambda_function.fn` env `DB_PASSWORD`, `LAMBDA_ONLY_KEY`; `aws_ecs_task_definition.svc` env `ECS_API_KEY`; `kubernetes_deployment.app` env `K8S_ENV_KEY` |
| minor | `infra` and `infra --disk` (tf) | both print `modules/net/main.tf  [terraform]` and the same `(sensitive)` labels |
| passes kept | `symbol aws_lambda_function.fn`, `references var.region`, `infra` (`broken.tf` listed, `gen.tf too_large`) | unchanged from `tf_outputs.txt`, except that `broken.tf` now also shows `syntax_errors` |

- [ ] **Step 6: Perf check (hot path: HCL parse, masking, binding).** Generate the fixtures with the generator used during planning: `resource "null_resource" "gen_N"` blocks, 2 MiB (`index.max_file_bytes` default) and 8 MiB (`max_file_bytes: 8388608`). Run `/usr/bin/time -l nice -n 10 /tmp/gl index` three times each, on the same machine as the 90d7c8f binary.

| measure | 90d7c8f (measured) | budget |
|---|---|---|
| HCL query allocation / tree allocation, 256 KiB dense module (`TestHCLDefinitionQueryAllocatesLessThanItsTree`) | 2.5x | ≤ 1.0x (prototype 0.88x) |
| the same ratio, 2 MiB profiled module | 2.0x | ≤ 0.8x (prototype 0.68x) |
| full `Parse` allocation, 2 MiB `.tf` | 1302 MiB | ≤ 800 MiB (prototype 750) |
| peak RSS, `index`, 2 MiB `.tf` | 828-843 MB | ≤ 760 MB (prototype 703-726) |
| peak RSS, `index`, 8 MiB `.tf` (opt-in) | 1.98-2.06 GB | ≤ 2.1 GB: no regression. Tree-bound, see decision 3 |
| `readTerraformFacts`, 2 MiB `.tf` | n/a | ≤ 150 ms (prototype 76 ms) |
| `BenchmarkMaskHCLValues` | n/a | ≥ 50 MB/s (prototype 139 MB/s) |
| `.tf` files parsed per index | 1 (plus a regex scan) | 1: the pipeline reads `res.Terraform` |

Expected: every row within budget. A row out of budget is a defect to find at its root, not a budget to raise.

---

## Self-review

- **Spec coverage.** Each verified item maps to a task in the Scope table:
  - D-SECRET → 1, 2, 3, including every command the finding names and the DB bytes.
  - D1 → 6 (namespace, `TF_VAR_` bridge, run-scoped and so needing no migration) and 7 (case-sensitivity).
  - D2 → 5.
  - D3 → 4: the unit row points at the block's own definition, so naming by address makes no duplicate. This was found when the prototype's `TestHCLResolution` recall fell to 12/20.
  - GAP → 8 (tree-sitter, `EnvKey` without a value field, `infraEdges` reused, high for literal keys and medium for jsonencode/heredoc, resource types listed with a reason).
  - Minor → 4 (comments) and 9 (format, sensitive flag).
  - PERF → 10 and 13, with the root cause measured and a budget stated.
  - Docs → 11. CHANGELOG → 12. Verification → 13.
- **Placeholders.** None. Every code step carries the code. Every test is real Go against the real helpers, which were read in SNAP: `isolate`, `run`, `runInfra`, `writeTree`, `indexTree`, `newTestRegistry`, `NewWriter`/`AddFile`/`AddSymbol`/`AddConfigUsage`/`IndexFileText`, `unitNames`, `hasProblem` and `parse`.
- **Every first test fails on 90d7c8f by behaviour.**
  - Task 2's first test fails on the missing `MaskValues` build. Its behavioural failure is stated.
  - Task 6's pipeline test and Task 8's confidence test compile only after their own step. Each task's other first test (`TestTerraformVariablesAreNotEnvironmentVariables`, `TestTerraformEnvironmentKeysAreRead`) fails by behaviour on 90d7c8f.
- **Type consistency.**
  - `TerraformFacts.Blocks/EnvKeys/Truncated`, `TerraformBlock.Address/Recovered` and `TerraformEnvKey.Block/Confidence/FromSecret` are used identically in `parse` and `infra`.
  - `infra.ParseParsed(path, src, *parse.Result)` is called in `pipeline.go` and `incremental.go`.
  - `ConfigKeyUsage.Declarations/Namespace/DisplayName` and `ConfigNamespaceTerraform` are used the same way in the registry, CLI, MCP and pipeline tests.
  - `model.TerraformVarFQNPrefix` is the single prefix, used by `analyze.TerraformVarFQN`, `configKeyIndex`, `ConfigReport` and `UndeclaredConfigReads`.
- **Hard rules.**
  - No `t.Skip`, retry, timeout, build tag, `//nolint` or exclusion is added.
  - Two existing assertions change.
    - `TestTerraform` gets stricter: it asserts the exact unit list where it checked membership.
    - `FuzzParse` counts a lone CR as a line for Terraform files only. That bound now matches the line numbers internal/parse gives every symbol. It is a correction, not a loosening, because the old bound was wrong for the new reader and no other format's bound changes.
  - Each commit is one logical change, with no AI attribution.
- **Invariants.**
  - Nothing new is `exact`.
  - Recovered units, jsonencode keys and heredoc keys are `medium`.
  - No value field is added anywhere.
  - The masker is stdlib-only, inside `internal/security`.
  - No network, no new table, no migration. The 0003 slot is not used.
- **Prototype validation.** This plan's code was compiled and run on a scratch copy of 90d7c8f.
  - **Ported:** Tasks 2-10 code; the docs (Task 11) and CHANGELOG (Task 12) were not ported.
  - **Tests that pass:**
    - `internal/security`, `internal/parse`, `internal/analyze/...`, `internal/registry`, `internal/pipeline`, `internal/mcp` and `internal/capability/...`;
    - the CLI tests matching `Config|Infra|Outline|Terraform|Discovery|Skeleton|Prune|Search|Explore|Context`;
    - 60 s of each new fuzz target, and `FuzzParse` at `-parallel 4`.
  - **Not checked:** `TestHistoryWalkOnTheDemoWorkspace` failed, and the whole `internal/cli` package hit its 10-minute timeout. The scratch copy has no `.git`, and that test walks git history. Neither touches this plan's files, but both must pass on the real branch in Task 13.
