const knex = require("knex")

const db = knex({ client: "pg" })

module.exports = db
