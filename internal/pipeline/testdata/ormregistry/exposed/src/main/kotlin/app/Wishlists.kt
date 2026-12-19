package app

import org.jetbrains.exposed.sql.Table

object Wishlists : Table("wish_list") {
    val id = integer("id").autoIncrement()
}
