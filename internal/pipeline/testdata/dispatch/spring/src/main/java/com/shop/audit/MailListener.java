package com.shop.audit;

import com.shop.orders.OrderPlaced;
import org.springframework.context.event.EventListener;
import org.springframework.stereotype.Component;

@Component
public class MailListener {
    @EventListener(OrderPlaced.class)
    public void sendMail() {
    }
}
