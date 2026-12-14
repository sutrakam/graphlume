import org.jetbrains.exposed.sql.*
import org.jetbrains.exposed.dao.id.IntIdTable

object Users : IntIdTable("app_users") {
    val name = varchar("name", 50)
}

object Cities : Table() {
    val id = integer("id")
}

fun load() {
    Users.selectAll().toList()
    Users.insert { it[name] = "a" }
    Cities.deleteWhere { Cities.id eq 1 }
    Users.update({ Users.id eq 1 }) { it[name] = "b" }
}
