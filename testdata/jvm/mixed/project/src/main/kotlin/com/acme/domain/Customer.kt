package com.acme.domain

open class Customer(val name: String) : Entity {
    override fun id(): Long = 0
}
