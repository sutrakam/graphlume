package ledger

// Extensions of types the repository does not declare. A call on a value whose
// stated type is that library type reaches the extension declared on it; the
// same name on another library type reaches nothing.
fun String.masked(): String = "***" // def kt.String.masked
fun Int.cents(): Int = this * 100 // def kt.Int.cents

class Teller {
    fun mask(id: String): String = id.masked() // call masked -> kt.String.masked high
    fun minor(amount: Int): Int = amount.cents() // call cents -> kt.Int.cents high
    fun other(amount: Long): Long = amount.cents() // call cents -> external
}
