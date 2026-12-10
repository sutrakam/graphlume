# Policy rule library

A set of ready-made rules for the `policy:` block. Each one is a small YAML file in `internal/policy/library/rules/` that compiles to the policy rule types you can already write by hand (`forbid_edge`, `acyclic_packages`, `no_new_deprecated_callers`). A library rule is checked by the same code as a hand-written one, so it reports the same file and line, honours `min_confidence`, and uses the same SARIF rule id. Nothing runs at check time except that check; no model is involved.

Each rule has parameters with conventional defaults. Override one to match your layout. An unknown parameter name is an error, so a typo never leaves a rule checking the default paths.

| Rule | What it enforces | Parameters (default) |
|---|---|---|
| `sql-parameterised` | Code never calls the helper that builds SQL from strings (the helper package's own files are exempt) | `code` (`internal/**`), `raw_sql` (`internal/**/rawsql/**`) |
| `pii-audit-log` | PII code has no direct dependency on the store. Whether the layer in between audits anything is not checked, and a rule cannot know your layer: a differently named layer passes silently | `pii` (`internal/pii/**`), `store` (`internal/store/**`) |
| `public-endpoint-auth` | Public handlers have no direct dependency on the service layer. Whether the code in between authenticates is not checked, and a rule cannot know your middleware: a differently named one passes silently | `public` (`internal/api/public/**`), `service` (`internal/service/**`) |
| `no-package-cycles` | Packages never depend on each other in a cycle | `scope` (`**`) |
| `no-deprecated-callers` | Changed files never call a definition marked deprecated | `scope` (`**`) |

These rules are structural: they check which code may depend on which, using the index's dependency edges. They do not read the text of a query or prove that a handler writes an audit record. They make the layering that gives those guarantees something the build can enforce.

Compile a rule in Go with `library.Compile(name, params)`; the result is a `policy.Policy` to merge into your block.
