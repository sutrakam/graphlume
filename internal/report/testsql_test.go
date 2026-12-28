package report

import "testing"

// SQL in a tests folder is a test's data, unless something says it is a
// migration: that is run wherever it is kept.
func TestIsTestSQL(t *testing.T) {
	for p, want := range map[string]bool{
		"tests/fixtures/users.sql":                  true,
		"pkg/store/test/seed.sql":                   true,
		"src/__tests__/schema.sql":                  true,
		"Tests/Data/Orders.SQL":                     true,
		"internal/db/testdata/0001_init.sql":        true,
		"db/schema.sql":                             false,
		"test.sql":                                  false,
		"db/latest/users.sql":                       false,
		"src/test/resources/db/migration/users.sql": false,
		"tests/migrations/users.sql":                false,
		"tests/V2__drop_users.sql":                  false,
		"tests/0002_drop_users.sql":                 false,
		"tests/20240131120000-drop.sql":             false,
		"tests/drop.sql":                            false,
		"tests/alter_users.sql":                     false,
		"tests/migrate_users.sql":                   false,
	} {
		if got := IsTestSQL(p); got != want {
			t.Errorf("IsTestSQL(%q) = %v, want %v", p, got, want)
		}
	}
}
