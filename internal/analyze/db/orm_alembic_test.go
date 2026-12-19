package db

import "testing"

func TestORMAlembicMigrationDeclaresTables(t *testing.T) {
	src := `"""init"""
from alembic import op
import sqlalchemy as sa


def upgrade():
    op.create_table(
        "item",
        sa.Column("id", sa.Integer(), nullable=False),
        sa.Column("title", sa.String(), nullable=True),
        sa.ForeignKeyConstraint(["owner_id"], ["user.id"]),
    )
    op.create_index(op.f("ix_item_title"), "item", ["title"], unique=False)
    op.add_column('user', sa.Column('full_name', sa.String()))
    op.alter_column("user", "email", existing_type=sa.String())
    op.drop_index("ix_old", table_name="legacy")
    op.create_foreign_key(None, "item", "user", ["owner_id"], ["id"])
    op.execute("select 1")
    # op.create_table("ghost")
    name = "dyn"
    op.drop_table(name)


def downgrade():
    op.drop_table("item")
`
	got := ORMStatements("alembic/versions/1_init.py", []byte(src))
	checkSummary(t, "v.py", src, []string{
		"7 alembic.create_table DDL item certain",
		"13 alembic.create_index DDL item certain",
		"14 alembic.add_column DDL user certain",
		"15 alembic.alter_column DDL user certain",
		"16 alembic.drop_index DDL legacy certain",
		"17 alembic.create_foreign_key DDL item certain",
		"25 alembic.drop_table DDL item certain",
	})
	if len(got) > 0 {
		if c := got[0].Columns; len(c) != 2 || c[0] != "id" || c[1] != "title" {
			t.Errorf("item columns = %v", c)
		}
		if got[0].Existing || !got[1].Existing {
			t.Errorf("only create_table declares")
		}
	}
	// `op` that is not Alembic's.
	checkSummary(t, "x.py", "import operator as op\nop.create_table(\"item\")\n", nil)
}
