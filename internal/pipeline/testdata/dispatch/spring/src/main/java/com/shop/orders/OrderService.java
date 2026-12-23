package com.shop.orders;

import org.springframework.context.ApplicationEventPublisher;
import org.springframework.stereotype.Service;

@Service
public class OrderService {
    private final ApplicationEventPublisher publisher;

    public OrderService(ApplicationEventPublisher publisher) {
        this.publisher = publisher;
    }

    public void place(long id) {
        publisher.publishEvent(new OrderPlaced(id));
    }

    public void placeLater(long id) {
        OrderPlaced event = new OrderPlaced(id);
        publisher.publishEvent(event);
    }
}
