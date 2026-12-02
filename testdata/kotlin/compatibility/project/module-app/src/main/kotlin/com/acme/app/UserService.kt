package com.acme.app

import com.acme.sales.Order
import com.acme.sales.User as SalesUser
import com.acme.support.*

class UserService(
    private val salesUser: SalesUser,
    val owner: User?,
    private val orders: MutableList<Order.LineItem>,
) : Command {
    var lastCommand: Command? = null
    private val cache = mutableMapOf<String, SalesUser>()

    fun findAll(): List<SalesUser> = emptyList()

    fun findSalesUser(id: Long): SalesUser? = null

    override fun execute() {}

    companion object {
        const val DEFAULT_LIMIT = 50

        fun create(owner: User): UserService = TODO()
    }
}

// Top-level functions and properties are not class members and are not drawn.
fun defaultService(): UserService = TODO()

val serviceName = "users"
