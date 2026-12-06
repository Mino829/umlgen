package com.acme.domain;

import java.util.List;

public class Order {
    private Customer customer;
    private List<LineItem> items;

    public Customer customer() {
        return customer;
    }

    public void add(LineItem item) {
    }
}
