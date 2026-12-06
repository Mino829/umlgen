package com.acme.web;

import com.acme.domain.Order;
import com.acme.service.OrderService;

public class OrderController {
    private final OrderService service;

    public OrderController(OrderService service) {
        this.service = service;
    }

    public Order find(long id) {
        return service.load(id);
    }
}
