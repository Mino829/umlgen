package com.acme.sales

import com.acme.shared.Auditable
import com.acme.shared.DomainType
import com.acme.shared.Identifiable

@DomainType
open class Order<T : Comparable<T>>(override val id: T) : Identifiable<T> {
    val lineItems: Array<LineItem> = emptyArray()
    internal var status: Status = Status.OPEN

    data class LineItem(val product: User, val quantity: Int)

    inner class Cursor(val position: Int) {
        fun current(): T? = null
    }
}

enum class Status(val code: String) {
    OPEN("o"),
    CLOSED("c");

    fun isOpen(): Boolean = this == OPEN
}

// A constructor call names the superclass; java.io.Serializable is external.
class RushOrder : Order<Long>(1L), java.io.Serializable

// Without a primary constructor the superclass is named without parentheses;
// analysed declarations decide that Order is a class and Auditable an interface.
class LegacyOrder : Order<Long>, Auditable {
    constructor(id: Long) : super(id)
}
