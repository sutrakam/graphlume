class Counter(start: Int) {
  val step = 1
  private var current: Int = start
  lazy val label = "counter"
  val (lo, hi) = (0, 10)

  def next(): Int = {
    val before = current
    var scratch = before + step
    current = scratch
    current
  }
}

object Defaults {
  val retries = 3
  final val name: String = "defaults"
  def build(): Counter = {
    val listener = new Runnable { val ignored = 0; def run(): Unit = () }
    new Counter(retries)
  }
}

trait Limits {
  val ceiling = 100
}
