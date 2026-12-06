package com.acme.service

import com.acme.domain.Order

interface OrderRepository {
    fun find(id: Long): Order?
    fun save(order: Order)
}
