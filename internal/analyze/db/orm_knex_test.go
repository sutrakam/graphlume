package db

import "testing"

func TestORMKnexFixture(t *testing.T) {
	checkSummary(t, "knex.js", string(fixture(t, "knex.js")), []string{
		"4 knex.createTable DDL accounts certain",
		"7 knex.dropTableIfExists DDL legacy_accounts certain",
		"11 knex.where READ accounts certain",
		"12 knex.insert WRITE accounts certain",
		"13 knex.update WRITE ledger certain",
		"14 knex.del WRITE sessions certain",
		"15 knex.from READ audit_log certain",
		"16 knex.into WRITE audit_log certain",
	})
	checkSummary(t, "knex_plain.js", string(fixture(t, "knex_plain.js")), nil)
}

func TestORMKyselyFixture(t *testing.T) {
	checkSummary(t, "kysely.ts", string(fixture(t, "kysely.ts")), []string{
		"4 kysely.createTable DDL person certain",
		"5 kysely.alterTable DDL person certain",
		"6 kysely.dropTable DDL pet certain",
		"10 kysely.selectFrom READ person certain",
		"11 kysely.insertInto WRITE person certain",
		"12 kysely.updateTable WRITE person certain",
		"13 kysely.deleteFrom WRITE pet certain",
	})
	checkSummary(t, "kysely_plain.ts", string(fixture(t, "kysely_plain.ts")), nil)
}
