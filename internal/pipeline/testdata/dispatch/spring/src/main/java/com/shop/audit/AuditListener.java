package com.shop.audit;

import com.shop.orders.OrderPlaced;
import org.springframework.context.event.EventListener;
import org.springframework.stereotype.Component;

@Component
public class AuditListener {
    @EventListener
    public void onOrder(OrderPlaced event) {
        record(event.id);
    }

    void record(long id) {
    }
}
