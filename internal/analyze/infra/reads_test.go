package infra

import (
	"encoding/json"
	"strings"
	"testing"
)

func readsOf(f File) map[string]KeyRead {
	out := map[string]KeyRead{}
	for _, r := range f.Reads {
		out[r.Mechanism+"|"+r.Name+"|"+itoaTest(r.Line)] = r
	}
	return out
}

func itoaTest(n int) string {
	b, _ := json.Marshal(n)
	return string(b)
}

const terraformRefsSrc = `variable "enable_nat" {}

locals {
  nat_count = var.single_nat ? 1 : length(var.azs)
  note      = "the text var.not_a_reference is prose"
}

# var.in_a_comment
resource "aws_nat_gateway" "this" {
  count = var.enable_nat && !var.reuse_ips ? local.nat_count : 0
  tags  = { Name = "${var.name}-nat" } /* var.in_a_block_comment */
  user_data = <<EOT
#!/bin/sh
echo var.in_a_script ${var.in_heredoc}
EOT
}

module "vpc" {
  source = "../../"
  name   = local.name
  cidr   = var.cidr
  count  = 1
}

module "remote" {
  source  = "terraform-aws-modules/s3-bucket/aws"
  version = "~> 4.0"
  bucket  = var.bucket
}

module "private" {
  source = "git::https://ghp_abcdefghijklmnopqrstuvwxyzABCDEFGHIJ@github.com/acme/mod.git"
}

output "nat_ids" {
  value = var.enable_nat ? aws_nat_gateway.this[*].id : []
}
`

// TestTerraformVariableReferences: a `var.x` in an expression is a read of the
// variable x, attributed to the block it sits in. Measured on
// terraform-aws-vpc before this: enable_nat_gateway had a declaration and no
// reader, although main.tf uses it on six lines.
func TestTerraformVariableReferences(t *testing.T) {
	f, ok := Parse("infra/main.tf", []byte(terraformRefsSrc))
	if !ok {
		t.Fatal(".tf not recognised")
	}
	if len(f.Problems) != 0 {
		t.Fatalf("brace tracking drifted: %+v", f.Problems)
	}
	got := readsOf(f)
	want := map[string]string{ // key -> enclosing block
		"terraform-var|single_nat|4":  "local.nat_count",
		"terraform-var|azs|4":         "local.nat_count",
		"terraform-var|enable_nat|10": "aws_nat_gateway.this",
		"terraform-var|reuse_ips|10":  "aws_nat_gateway.this",
		"terraform-var|name|11":       "aws_nat_gateway.this",
		"terraform-var|in_heredoc|14": "aws_nat_gateway.this",
		"terraform-var|cidr|21":       "module.vpc",
		"terraform-var|bucket|28":     "module.remote",
		"terraform-var|enable_nat|36": "output.nat_ids",
		// A module call with a source in this repository sets that module's
		// variables: medium, because the name crosses a directory.
		"terraform-module-arg derived|name|20": "module.vpc",
		"terraform-module-arg derived|cidr|21": "module.vpc",
	}
	for k, block := range want {
		r, ok := got[k]
		if !ok {
			t.Errorf("read %q missing; got %v", k, keysOf(got))
			continue
		}
		if r.Block != block {
			t.Errorf("read %q sits in %q, want %q", k, r.Block, block)
		}
	}
	if len(got) != len(want) {
		t.Errorf("%d reads, want %d: %v", len(got), len(want), keysOf(got))
	}
	for k := range got {
		for _, never := range []string{"not_a_reference", "in_a_comment", "in_a_block_comment", "in_a_script", "|count|", "|source|", "|version|", "derived|bucket"} {
			if strings.Contains(k, never) {
				t.Errorf("%q is not a reference to a variable of this repository: %s", never, k)
			}
		}
	}
}

// TestTerraformModuleSource: the module a block instantiates is stated where
// an image is, redacted like one.
func TestTerraformModuleSource(t *testing.T) {
	f, _ := Parse("infra/main.tf", []byte(terraformRefsSrc))
	src := map[string]string{}
	for _, u := range f.Units {
		if u.Type == "module" {
			src[u.Name] = u.Image
		}
	}
	if src["vpc"] != "../../" {
		t.Errorf("module vpc source = %q, want ../../", src["vpc"])
	}
	if src["remote"] != "terraform-aws-modules/s3-bucket/aws" {
		t.Errorf("module remote source = %q", src["remote"])
	}
	if strings.Contains(src["private"], "ghp_abcdefghijklmnopqrstuvwxyzABCDEFGHIJ") {
		t.Errorf("a credential in a module source was kept: %q", src["private"])
	}
	// The existing rule holds: no attribute value other than a module source
	// leaves the file.
	blob, _ := json.Marshal(f)
	for _, never := range []string{"prose", "~> 4.0", "#!/bin/sh"} {
		if strings.Contains(string(blob), never) {
			t.Errorf("a value reached the result: %q", never)
		}
	}
}

const helmTemplateSrc = `apiVersion: apps/v1
kind: Deployment
metadata:
  name: {{ .Values.frontend.name }}
spec:
  template:
    spec:
      containers:
        - name: server
          image: {{ .Values.images.repository }}/{{ .Values.frontend.name }}:{{ .Values.images.tag | default .Chart.AppVersion }}
          env:
          - name: PORT
            value: "8080"
          {{- if .Values.tracing.enabled }}
          - name: COLLECTOR_ADDR
            value: "{{ .Values.collector.name }}:4317"
          {{- end }}
          - name: CYMBAL_BRANDING
            value: {{ .Values.frontend.cymbalBranding | quote }}
          - name: DB_PASSWORD
            valueFrom:
              secretKeyRef:
                name: db
                key: password
          {{/* .Values.in.a.comment */}}
          {{- if eq .Values.db.type "spanner" }}
          - name: SPANNER_CONNECTION_STRING
          {{- else }}
          - name: REDIS_ADDR
          {{- end }}
            value: {{ .Values.db.connectionString | quote }}
          resources:
            {{- toYaml .Values.frontend.resources | nindent 12 }}
          # .Values.outside.an.action
`

// TestHelmTemplateValuesAndEnv: an unrendered template still names the values
// keys it uses and the environment variables it sets. Measured on
// microservices-demo before this: CYMBAL_BRANDING, read by handlers.go, was
// "not declared anywhere", and frontend.cymbalBranding had no reader.
func TestHelmTemplateValuesAndEnv(t *testing.T) {
	f, ok := Parse("chart/templates/frontend.yaml", []byte(helmTemplateSrc))
	if !ok {
		t.Fatal("helm template not recognised")
	}
	if !hasProblem(f, ReasonTemplated) {
		t.Error("the template is still unrendered and must say so")
	}
	if len(f.Units) != 0 {
		t.Errorf("a template must not be reported as declaring objects: %+v", f.Units)
	}

	got := readsOf(f)
	want := map[string]string{ // key -> env var it supplies
		"helm-values|frontend.name|4":            "",
		"helm-values|images.repository|10":       "",
		"helm-values|frontend.name|10":           "",
		"helm-values|images.tag|10":              "",
		"helm-values|tracing.enabled|14":         "",
		"helm-values|collector.name|16":          "COLLECTOR_ADDR",
		"helm-values|frontend.cymbalBranding|19": "CYMBAL_BRANDING",
		"helm-values|db.type|26":                 "",
		// The name is one of two, so the value is attributed to neither.
		"helm-values|db.connectionString|31": "",
		"helm-values|frontend.resources|33":  "",
	}
	for k, env := range want {
		r, ok := got[k]
		if !ok {
			t.Errorf("read %q missing; got %v", k, keysOf(got))
			continue
		}
		if r.EnvName != env {
			t.Errorf("read %q supplies env %q, want %q", k, r.EnvName, env)
		}
	}
	if len(got) != len(want) {
		t.Errorf("%d reads, want %d: %v", len(got), len(want), keysOf(got))
	}

	if len(f.KeySets) != 1 || f.KeySets[0].Type != "helm-template-env" {
		t.Fatalf("env key set: %+v", f.KeySets)
	}
	lines := map[string]int{}
	for _, k := range f.KeySets[0].Keys {
		lines[k.Name] = k.Line
	}
	wantEnv := map[string]int{"PORT": 12, "COLLECTOR_ADDR": 15, "CYMBAL_BRANDING": 18, "DB_PASSWORD": 20,
		"SPANNER_CONNECTION_STRING": 27, "REDIS_ADDR": 29}
	for name, line := range wantEnv {
		if lines[name] != line {
			t.Errorf("env %s declared at line %d, want %d (%v)", name, lines[name], line, lines)
		}
	}
	if _, ok := lines["server"]; ok || len(lines) != len(wantEnv) {
		t.Errorf("only entries followed by value: or valueFrom: are variables: %v", lines)
	}
	blob, _ := json.Marshal(f)
	if strings.Contains(string(blob), "8080") || strings.Contains(string(blob), "4317") {
		t.Errorf("a value reached the result: %s", blob)
	}
}

func keysOf(m map[string]KeyRead) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}
