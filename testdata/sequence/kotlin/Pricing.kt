package seqshop

fun total(order: Order): Money = Money(order.lines.size)

fun discount(amount: Money): Money = amount

fun now(): Long = 0L

fun Order.summarize(): String = "order $priority"

operator fun Money.plus(other: Money): Money = Money(cents + other.cents)

infix fun Money.merge(other: Money): Money = this + other

class Order(val lines: List<String>, val priority: Int) {
    val total: Int
        get() = computeTotal()

    var note: String = ""
        set(value) {
            field = value
            audit()
        }

    private fun computeTotal(): Int = lines.size

    private fun audit() {}
}

class Money(val cents: Int)

class Audit {
    fun record() {}
}

class Receipt {
    fun stamp() {}
}

object Registry {
    init {
        reset()
    }

    fun register(checkout: Checkout) {
        count()
    }

    private fun count() {}

    private fun reset() {}
}
