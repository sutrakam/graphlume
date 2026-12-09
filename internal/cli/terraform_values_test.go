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
	parallelTest(t)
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
