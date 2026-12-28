const db = require("../lib/db")
const cache = require("../lib/cache")

module.exports = {
  async list(ctx) {
    ctx.body = await db("tags").pluck("name")
  },

  async add(ctx) {
    await db("tags").insert({ name: ctx.request.body.name })
  },

  async joined(ctx) {
    ctx.body = await db("tags").join("sessions", "tags.sid", "sessions.id").select()
    ctx.path = path.join("tags", "sessions")
  },

  async cached(ctx) {
    ctx.body = cache("sessions").first()
    ctx.note = "tags are stored in the tags table"
  },
}
