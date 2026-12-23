package analyze

import (
	"strings"
	"testing"
)

// TestJPQLNamesEntitiesNotTables: the string of a Spring Data @Query is JPQL,
// so what follows FROM is an entity class and is staged as a reference to it;
// a native query, and a Room DAO's @Query, are SQL and name tables.
func TestJPQLNamesEntitiesNotTables(t *testing.T) {
	cases := []struct {
		name, path, src string
		want            []string
	}{
		{
			"spring data", "OwnerRepository.java", `package app;
import org.springframework.data.jpa.repository.Query;
public interface OwnerRepository {
    @Query("SELECT o FROM Owner o WHERE o.id = :id")
    Owner lookup(Integer id);
}`, []string{"@entity:?:owner jpa.@Query"},
		},
		{
			"native query", "OwnerRepository.java", `package app;
import org.springframework.data.jpa.repository.Query;
public interface OwnerRepository {
    @Query(value = "SELECT o.id FROM owners o WHERE o.id = :id", nativeQuery = true)
    Integer lookup(Integer id);
}`, []string{"owners SELECT"},
		},
		{
			"room dao", "TaskDao.kt", `package app
import androidx.room.Dao
import androidx.room.Query
@Dao
interface TaskDao {
    @Query("SELECT * FROM task WHERE id = :id")
    fun getById(id: String): Task
}`, []string{"task SELECT"},
		},
	}
	for _, c := range cases {
		var got []string
		for _, st := range statementsIn(c.path, []byte(c.src)) {
			if strings.HasPrefix(st.Verb, "jpa.") && st.Verb != "jpa.@Query" || strings.HasPrefix(st.Verb, "room.") {
				continue // the ORM readers' own rows, tested with them
			}
			got = append(got, strings.Join(st.Tables, ",")+" "+st.Verb)
		}
		if strings.Join(got, "; ") != strings.Join(c.want, "; ") {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}
