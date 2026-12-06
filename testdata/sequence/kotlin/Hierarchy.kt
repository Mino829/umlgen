package seqshop

open class Base(val name: String) {
    private val label = format(name)

    init {
        prepare()
    }

    open fun describe(): String = name

    fun finalMember() {}

    private fun prepare() {}

    private fun format(value: String): String = value
}

class Derived(name: String) : Base(name) {
    constructor() : this("default") {
        finalMember()
    }

    override fun describe(): String = "derived"
}

class Plain : Base {
    constructor(id: Int) : super("plain") {
        finalMember()
    }
}

abstract class Shape {
    abstract fun area(): Double

    fun render() {
        area()
    }
}

class Square : Shape() {
    override fun area(): Double = 1.0
}

sealed class Result {
    abstract fun show(): String
}

class Success : Result() {
    override fun show(): String = "ok"
}

class Failure : Result() {
    override fun show(): String = "failed"
}

enum class Mode {
    FAST {
        override fun speed(): Int = 2
    },
    SLOW;

    open fun speed(): Int = 1
}

fun shapes(result: Result, mode: Mode) {
    Square().render()
    result.show()
    mode.speed()
    Mode.FAST.speed()
}
