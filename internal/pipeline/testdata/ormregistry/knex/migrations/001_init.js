exports.up = function (knex) {
  return knex.schema
    .createTable("tags", function (table) {
      table.increments("id")
    })
    .createTable("sessions", function (table) {
      table.increments("id")
    })
}
