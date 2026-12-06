package seqshop

class Formatter {
    fun format(value: Int): String = "int"

    fun format(value: String, upper: Boolean = false): String = "string"

    fun format(value: Int, width: Int, vararg extra: String): String = "wide"

    fun use() {
        format(1)
        format("x")
        format("x", upper = true)
        format(1, 2, "a", "b")
        format(value = 3)
        format(value = "x".length)
    }
}
