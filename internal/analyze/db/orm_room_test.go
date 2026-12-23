package db

import "testing"

func TestORMRoomEntityAndDao(t *testing.T) {
	entity := `package x

import androidx.room.Entity
import androidx.room.PrimaryKey

@Entity(
    tableName = "task"
)
data class LocalTask(
    @PrimaryKey val id: String,
)

@Entity
class Tag(val id: String)
`
	checkSummary(t, "LocalTask.kt", entity, []string{
		"9 room.Entity DDL task certain",
		"14 room.Entity DDL tag",
	})
	dao := `package x

import androidx.room.Dao
import androidx.room.Query
import androidx.room.Upsert
import androidx.room.Delete

@Dao
interface TaskDao {
    @Query("SELECT * FROM task")
    fun observeAll(): Flow<List<LocalTask>>

    @Upsert
    suspend fun upsert(task: LocalTask)

    @Upsert
    suspend fun upsertAll(tasks: List<LocalTask>)

    @Delete
    fun remove(vararg task: LocalTask): Int

    @Insert(onConflict = OnConflictStrategy.REPLACE)
    fun addIds(ids: List<String>)
}
`
	checkSummary(t, "TaskDao.kt", dao, []string{
		"14 room.Upsert WRITE @entity::localtask certain",
		"17 room.Upsert WRITE @entity::localtask certain",
		"20 room.Delete WRITE @entity::localtask certain",
	})
	java := `import androidx.room.*;

@Entity(tableName = "users")
public class User { }

@Dao
interface UserDao {
    @Insert
    void insertAll(User... users);
}
`
	checkSummary(t, "UserDao.java", java, []string{
		"4 room.Entity DDL users certain",
		"9 room.Insert WRITE users certain",
	})
	// JPA's @Entity is not Room's: it stays with the JPA reader.
	checkSummary(t, "Plain.kt", "import javax.persistence.Entity\n@Entity\nclass Tag\n", []string{"3 jpa.@Entity DDL tag certain"})
}
