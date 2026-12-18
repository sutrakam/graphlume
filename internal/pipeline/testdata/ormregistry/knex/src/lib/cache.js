module.exports = function cache(name) {
  return { first() { return name }, insert() {} }
}
