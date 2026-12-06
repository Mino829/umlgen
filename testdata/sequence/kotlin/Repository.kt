package seqshop

interface Repository {
    fun save(order: Order)
}

class MemoryRepository : Repository {
    override fun save(order: Order) {
        store(order)
    }

    private fun store(order: Order) {}
}

class SqlRepository : Repository {
    override fun save(order: Order) {
        execute("insert")
    }

    private fun execute(sql: String) {}
}
