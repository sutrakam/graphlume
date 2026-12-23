package db

import "testing"

func TestORMExposedFixture(t *testing.T) {
	checkSummary(t, "Tables.kt", string(fixture(t, "Tables.kt")), []string{
		"4 exposed.table DDL app_users certain",
		"8 exposed.table DDL cities",
		"13 exposed.selectAll READ app_users certain",
		"14 exposed.insert WRITE app_users certain",
		"15 exposed.deleteWhere WRITE cities",
		"16 exposed.update WRITE app_users certain",
	})
	checkSummary(t, "Tables_plain.kt", string(fixture(t, "Tables_plain.kt")), nil)
}
