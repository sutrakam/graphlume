package db

import "testing"

func TestORMDieselFixture(t *testing.T) {
	checkSummary(t, "schema.rs", string(fixture(t, "schema.rs")), []string{
		"4 diesel.table DDL users certain",
		"12 diesel.table DDL blog_posts certain",
		"18 diesel.insert_into WRITE users certain",
		"19 diesel.filter READ users certain",
		"20 diesel.update WRITE blog_posts certain",
		"21 diesel.delete WRITE users certain",
		"22 diesel.count READ comments",
	})
	checkSummary(t, "schema_plain.rs", string(fixture(t, "schema_plain.rs")), nil)
}

func TestORMSeaORMFixture(t *testing.T) {
	checkSummary(t, "cake.rs", string(fixture(t, "cake.rs")), []string{
		"4 seaorm.entity DDL cake certain",
		"12 seaorm.find READ cake certain",
		"16 seaorm.delete_by_id WRITE cake certain",
	})
	checkSummary(t, "cake_plain.rs", string(fixture(t, "cake_plain.rs")), nil)
}
