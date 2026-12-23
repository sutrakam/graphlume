package app

import org.jetbrains.exposed.sql.*
import org.jetbrains.exposed.sql.SqlExpressionBuilder.eq

class WishDao {
    fun all(): List<Int> {
        return Wishlists.selectAll().map { it[Wishlists.id] }
    }

    fun remove(id: Int) {
        Wishlists.deleteWhere { Wishlists.id eq id }
    }
}
