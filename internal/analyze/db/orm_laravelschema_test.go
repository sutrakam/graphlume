package db

import "testing"

func TestORMLaravelMigrationDeclaresTables(t *testing.T) {
	src := `<?php
use Illuminate\Support\Facades\Schema;

class CreateFavoritesTable extends Migration
{
    public function up()
    {
        Schema::create('favorites', function (Blueprint $table) {
            $table->increments('id');
            $table->unsignedInteger('user_id');
            $table->timestamps();
            $table->foreign('user_id')
                ->references('id')
                ->on('users');
        });
        Schema::table('users', function (Blueprint $table) {
            $table->string('bio');
        });
    }

    public function down()
    {
        // Schema::drop('ghosts');
        Schema::dropIfExists('favorites');
    }
}
`
	got := ORMStatements("database/migrations/1_create_favorites_table.php", []byte(src))
	checkSummary(t, "m.php", src, []string{
		"8 eloquent.Schema.create DDL favorites certain",
		"16 eloquent.Schema.table DDL users certain",
		"24 eloquent.Schema.dropIfExists DDL favorites certain",
	})
	if len(got) == 3 {
		if c := got[0].Columns; len(c) != 4 || c[0] != "id" || c[1] != "user_id" || c[3] != "updated_at" {
			t.Errorf("favorites columns = %v", c)
		}
		if got[0].Existing || !got[1].Existing || !got[2].Existing {
			t.Errorf("only Schema::create declares")
		}
	}
	checkSummary(t, "x.php", "<?php\n$schema->create('favorites');\n", nil)
}
