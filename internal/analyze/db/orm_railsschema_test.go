package db

import "testing"

func TestORMRailsSchemaDeclaresTables(t *testing.T) {
	src := `ActiveRecord::Schema.define(version: 20160712061551) do

  create_table "taggings", force: :cascade do |t|
    t.integer  "tag_id"
    t.string   "context", limit: 128
    t.references :tagger
    t.timestamps
  end

  add_index "taggings", ["tag_id"], name: "taggings_idx"

  create_table :tags do |t|
    t.string "name"
  end
  # create_table "ghosts"
end
`
	got := ORMStatements("db/schema.rb", []byte(src))
	checkSummary(t, "db/schema.rb", src, []string{
		"3 activerecord.create_table DDL taggings certain",
		"10 activerecord.add_index DDL taggings certain",
		"12 activerecord.create_table DDL tags certain",
	})
	if len(got) == 3 {
		if c := got[0].Columns; len(c) != 5 || c[0] != "tag_id" || c[2] != "tagger_id" || c[4] != "updated_at" {
			t.Errorf("taggings columns = %v", c)
		}
		if got[0].Existing || !got[1].Existing {
			t.Errorf("create_table declares, add_index works on an existing table: %v %v", got[0].Existing, got[1].Existing)
		}
	}
	mig := "class AddBio < ActiveRecord::Migration[5.0]\n  def change\n    add_column :users, :bio, :text\n    drop_table(:legacy)\n  end\nend\n"
	checkSummary(t, "db/migrate/1_add_bio.rb", mig, []string{
		"3 activerecord.add_column DDL users certain",
		"4 activerecord.drop_table DDL legacy certain",
	})
	// The same words outside a schema or migration file declare nothing.
	checkSummary(t, "lib/report.rb", "def create_table(name)\nend\ncreate_table \"report\"\n", nil)
}
