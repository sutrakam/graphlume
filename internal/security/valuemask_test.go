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
