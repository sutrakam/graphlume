package multirepo

import (
	"context"
	"fmt"
	"math/rand/v2"
	"slices"
	"testing"
)

// allLinks is every contract_links row, rendered with the contracts' keys so
// two workspaces built the same way compare by content.
func allLinks(t *testing.T, m *WorkspaceManager) []string {
	t.Helper()
	rows, err := m.db.QueryContext(context.Background(), `
		SELECT s.service_id, s.direction, s.contract_kind, s.canonical_key,
		       d.service_id, d.direction, d.canonical_key, l.link_kind, l.confidence, l.match_rule
		  FROM contract_links l
		  JOIN exported_contracts s ON s.id = l.src_contract_id
		  JOIN exported_contracts d ON d.id = l.dst_contract_id`)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		var f [10]string
		if err := rows.Scan(&f[0], &f[1], &f[2], &f[3], &f[4], &f[5], &f[6], &f[7], &f[8], &f[9]); err != nil {
			t.Fatal(err)
		}
		out = append(out, fmt.Sprint(f))
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	// Two identical contracts of one service give two rows that render alike.
	slices.Sort(out)
	return slices.Compact(out)
}

// bruteForceLinks is the link set by definition: every ordered pair of
// contracts of two different services that matchContractPair accepts.
func bruteForceLinks(t *testing.T, m *WorkspaceManager) []string {
	t.Helper()
	rows, err := m.db.QueryContext(context.Background(), `SELECT `+contractCols+` FROM exported_contracts ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	all, err := scanContracts(rows, 0)
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	var out []string
	for _, a := range all {
		for _, b := range all {
			if a.serviceID == b.serviceID {
				continue
			}
			kind, conf, rule, ok := matchContractPair(a, b)
			if !ok {
				continue
			}
			s := fmt.Sprint([10]string{a.serviceID, a.direction, a.kind, a.key, b.serviceID, b.direction, b.key, kind, conf, rule})
			if !seen[s] {
				seen[s] = true
				out = append(out, s)
			}
		}
	}
	slices.Sort(out)
	return out
}

// TestContractCandidatesFindEveryLink: candidates are now fetched once per
// distinct question, and a route with a method leaves out routes that state
// another. Over random workspaces — routes with and without methods, in
// either case, a method that is not plain letters, templates, topics, gRPC
// methods, tables, packages, and provider rows rewritten as an older build
// left them (match_key empty, or the v2 migration's lower-cased backfill) —
// the links are exactly the pairs matchContractPair accepts.
func TestContractCandidatesFindEveryLink(t *testing.T) {
	methods := []string{"GET ", "get ", "POST ", "Post ", "", "DELETE ", "M-SEARCH "}
	paths := []string{"/orders", "/orders/:id", "/orders/{id}/items", "/users/1", "/users/:id", "/a/b/c", "/:x"}
	for seed := uint64(1); seed <= 25; seed++ {
		r := rand.New(rand.NewPCG(seed, 7))
		m := newTestWorkspace(t)
		nsvc := 2 + r.IntN(5)
		for s := 0; s < nsvc; s++ {
			var cs []ExportedContract
			for i := r.IntN(12); i >= 0; i-- {
				dir := []string{"consumes", "provides", "writes", "reads"}[r.IntN(4)]
				switch r.IntN(5) {
				case 0, 1:
					cs = append(cs, contract(dir, "http_route", methods[r.IntN(len(methods))]+paths[r.IntN(len(paths))], "high", "heuristic"))
				case 2:
					cs = append(cs, contract(dir, "queue_topic", []string{"pay.done", "kafka:pay.done", "orders"}[r.IntN(3)], "medium", "heuristic"))
				case 3:
					cs = append(cs, contract(dir, "grpc_method", []string{"pkg.Svc/Get", "PKG.svc/get"}[r.IntN(2)], "high", "heuristic"))
				default:
					cs = append(cs, contract(dir, []string{"db_table", "shared_pkg"}[r.IntN(2)], []string{"users", "Users", "lib"}[r.IntN(3)], "low", "heuristic"))
				}
			}
			mustSync(t, m, svcFor(fmt.Sprintf("s%d", s), 1, 0), cs...)
			if s == 0 {
				// The first service's routes as older builds wrote them.
				if _, err := m.db.ExecContext(context.Background(), `
					UPDATE exported_contracts SET match_key = CASE WHEN id % 2 = 0 THEN '' ELSE lower(trim(canonical_key)) END
					 WHERE contract_kind = 'http_route'`); err != nil {
					t.Fatal(err)
				}
			}
		}
		// Every service but the first syncs again, so each pair has been
		// linked by the later service's sync with the older rows in place.
		for s := 1; s < nsvc; s++ {
			var keep []ExportedContract
			rows, err := m.db.QueryContext(context.Background(), `
				SELECT direction, contract_kind, canonical_key, confidence, source FROM exported_contracts
				 WHERE service_id = ? ORDER BY id`, fmt.Sprintf("s%d", s))
			if err != nil {
				t.Fatal(err)
			}
			for rows.Next() {
				var d, k, key, c, src string
				if err := rows.Scan(&d, &k, &key, &c, &src); err != nil {
					t.Fatal(err)
				}
				keep = append(keep, contract(d, k, key, c, src))
			}
			_ = rows.Close()
			mustSync(t, m, svcFor(fmt.Sprintf("s%d", s), 1, 0), keep...)
		}
		got, want := allLinks(t, m), bruteForceLinks(t, m)
		if !slices.Equal(got, want) {
			t.Fatalf("seed %d: links\n%v\nwant every accepted pair\n%v", seed, got, want)
		}
	}
}

// TestHTTPMethodKey: only a method of plain upper-case letters is recorded
// for filtering; a missing one is recorded as missing; anything else is
// unknown and never filtered on.
func TestHTTPMethodKey(t *testing.T) {
	for in, want := range map[string]string{"GET": "M:GET", "": "M:", "M-SEARCH": "", "GÉT": "", "get": ""} {
		if got := httpMethodKey(in); got != want {
			t.Errorf("httpMethodKey(%q) = %q, want %q", in, got, want)
		}
	}
}
