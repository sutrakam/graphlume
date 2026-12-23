package db

import "testing"

func TestORMEctoFixture(t *testing.T) {
	checkSummary(t, "user.ex", string(fixture(t, "user.ex")), []string{
		"5 ecto.schema DDL users certain",
		"10 ecto.from READ users certain",
		"14 ecto.from READ users certain",
		"18 ecto.delete_all WRITE sessions certain",
		"19 ecto.insert_all WRITE audit_log certain",
	})
	checkSummary(t, "user_plain.ex", string(fixture(t, "user_plain.ex")), nil)
}
