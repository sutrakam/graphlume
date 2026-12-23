trait Settings {
  val name: String
  var retries: Int
  protected val timeout: Long
}
