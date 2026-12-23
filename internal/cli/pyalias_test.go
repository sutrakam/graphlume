package cli

import (
	"os"
	"path/filepath"
	"testing"
)

// Two services in one repository each root their own `app` package. A call
// through `from app.services import non_po_reasons as svc` binds to the
// module that import names in the caller's own service: the aliased member
// import was dropped, and the call bound by name alone to a same-named
// function in the other service, at medium confidence.
func TestAliasedModuleImportBindsInTheCallersService(t *testing.T) {
	parallelTest(t)
	root := isolate(t)
	files := map[string]string{
		"inventory/app/__init__.py":                "",
		"inventory/app/services/__init__.py":       "",
		"inventory/app/services/non_po_reasons.py": "async def user_names(db, ids):\n    return {}\n",
		"inventory/app/api/__init__.py":            "",
		"inventory/app/api/routes.py":              "from shared.audit.service import AuditService\nfrom app.services import non_po_reasons as svc\n\nasync def pending(db):\n    return await svc.user_names(db, {1})\n",
		"tasks/app/__init__.py":                    "",
		"tasks/app/services/__init__.py":           "",
		"tasks/app/services/explore/__init__.py":   "",
		"tasks/app/services/explore/service.py":    "async def user_names(db, ids):\n    return {}\n",
		"shared/__init__.py":                       "",
		"shared/audit/__init__.py":                 "",
		"shared/audit/service.py":                  "class AuditService:\n    pass\n",
	}
	for name, body := range files {
		p := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, args := range [][]string{{"init"}, {"index"}, {"resolve", "--accuracy", "fast"}} {
		if out, err := run(t, root, args...); err != nil {
			t.Fatalf("%v: %v\n%s", args, err, out)
		}
	}
	db := corpusDB(t, root)
	var path, conf string
	if err := db.QueryRow(`SELECT df.path, e.confidence FROM edges_v e
		JOIN symbols s ON s.id = e.src_id JOIN symbols d ON d.id = e.dst_id JOIN files df ON df.id = d.file_id
		WHERE e.kind = 'CALLS' AND s.name = 'pending' AND d.name = 'user_names'`).Scan(&path, &conf); err != nil {
		t.Fatalf("no call edge from pending to user_names: %v", err)
	}
	if path != "inventory/app/services/non_po_reasons.py" || conf != "high" {
		t.Fatalf("pending -> user_names bound to %s at %s", path, conf)
	}
}
