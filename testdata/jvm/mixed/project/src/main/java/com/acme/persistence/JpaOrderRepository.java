package com.acme.persistence;

import com.acme.domain.Order;
import com.acme.service.OrderRepository;

public class JpaOrderRepository implements OrderRepository {
    public Order find(long id) {
        return null;
    }

    public void save(Order order) {
    }
}
