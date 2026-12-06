package seqshop.stress

import seqshop.Order
import seqshop.summarize

typealias Handler = (String) -> Unit

typealias TextBox = Box<String>

class Box<T>(private var value: T) {
    operator fun get(index: Int): T = value

    operator fun set(index: Int, item: T) {
        value = item
    }

    operator fun invoke(): T = value

    fun <R> map(transform: (T) -> R): Box<R> = Box(transform(value))
}

class Outer {
    fun outerWork() {}

    inner class Inner {
        fun work() {
            this@Outer.outerWork()
            outerWork()
        }
    }
}

interface Listener {
    fun onEvent(name: String)
}

class Dispatcher {
    private val listeners = mutableListOf<Listener>()

    fun register(): Listener {
        val listener = object : Listener {
            override fun onEvent(name: String) {
                trace(name)
            }
        }
        listeners.add(listener)
        return listener
    }

    fun fire(listener: Listener) {
        listener.onEvent("x")
    }

    fun `odd name`() {}

    fun ünïcode() {}

    fun names(order: Order) {
        `odd name`()
        ünïcode()
        order.summarize()
        class Local {
            fun go() {
                trace("local")
            }
        }
        Local().go()
    }
}

fun trace(message: String) {}

fun stress(store: TextBox, values: List<Int>, vararg extra: Int) {
    val (first, second) = Pair(1, 2)
    val text = "first=$first ${store.map { it.length }}"
    store[0] = "a"
    val read = store[0]
    val called = store()
    when {
        first > 1 -> trace("big")
        values.isEmpty() -> trace("empty")
        else -> trace("other")
    }
    when (second) {
        in 1..3 -> trace("small")
        is Int -> trace("int")
    }
    for (i in 0 until 10 step 2) {
        if (i == 4) break
    }
    values.map { v -> v * 2 }.filter { it > 3 }.forEach { trace("$it") }
    outer@ for (x in values) {
        for (y in values) {
            if (y == x) continue@outer
        }
    }
    run inner@{
        trace("before")
        return@inner
    }
    val handler: Handler = { message -> trace(message) }
    handler("x")
    column {
        row {
            cell()
            trace("cell")
        }
    }
    val condition = (Users.name eq "x") and (Users.age greater 3)
    val nothing = values.firstOrNull()?.let { it + 1 } ?: return
    platformName()
}

fun column(content: () -> Unit) {
    content()
}

fun row(content: RowScope.() -> Unit) {}

class RowScope {
    fun cell() {}
}

object Users {
    val name = Column("name")
    val age = Column("age")
}

class Column(val label: String) {
    infix fun eq(value: String): Condition = Condition()

    infix fun greater(value: Int): Condition = Condition()
}

class Condition {
    infix fun and(other: Condition): Condition = this
}
