package seqshop

import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.async
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext

class Checkout(private val repository: Repository, private val audit: Audit) {
    val rates by lazy { loadRates() }

    fun placeOrder(order: Order, valid: Boolean): Money {
        val amount = discount(total(input(order)))
        if (valid && check(order)) {
            notify(order)
        } else {
            reject(order)
        }
        for (line in order.lines) {
            log(line)
        }
        repository.save(order)
        when (order.priority) {
            1 -> express(order)
            2, 3 -> standard(order)
            else -> log(order)
        }
        fun stamp() = now()
        stamp()
        return amount
    }

    fun exceptional(order: Order) {
        try {
            notify(order)
        } catch (e: IllegalStateException) {
            reject(order)
        } finally {
            done()
        }
        cleanup()
    }

    fun dynamic(order: Order, base: Base, callback: (Order) -> Unit) {
        callback(order)
        base.describe()
        val inline = { log(order) }
        inline()
        val current = rates
        order.summarize()
        Derived("x").describe()
    }

    fun recur(n: Int): Int = if (n <= 0) 0 else recur(n - 1)

    suspend fun fetch(order: Order): Order {
        delay(10)
        return order
    }

    suspend fun sync(scope: CoroutineScope, order: Order) {
        val loaded = fetch(order)
        scope.launch {
            notify(loaded)
        }
        val deferred = scope.async { fetch(order) }
        deferred.await()
        withContext(Dispatchers.IO) {
            log(order)
        }
    }

    fun scoped(order: Order?): Int {
        order?.let { notify(it) }
        val receipt = Receipt().apply { stamp() }
        with(audit) {
            record()
        }
        repeat(2) {
            log(order)
        }
        order?.also { found ->
            if (found.priority > 1) return@also
            express(found)
        }
        return order?.run { lines.size } ?: 0
    }

    fun pricing(order: Order, a: Money, b: Money): Money {
        val sum = a + b
        val merged = a merge b
        val created = Checkout.create()
        Registry.register(created)
        val count = order.total
        order.note = "fast"
        return sum
    }

    private fun input(order: Order): Order = order
    private fun check(order: Order): Boolean = true
    fun notify(order: Order) {}
    fun reject(order: Order) {}
    fun log(value: Any?) {}
    fun express(order: Order) {}
    fun standard(order: Order) {}
    fun done() {}
    fun cleanup() {}
    private fun loadRates(): Int = 1

    companion object {
        fun create(): Checkout = Checkout(MemoryRepository(), Audit())
    }
}
