package com.acme.service

import com.acme.domain.Order

class OrderService(private val repository: OrderRepository) : BaseService() {
    fun load(id: Long): Order? = repository.find(id)
}
