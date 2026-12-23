package com.shop.legacy;

import org.springframework.context.event.EventListener;

public class LegacyListener {
    @EventListener
    public void onLegacy(OrderPlaced event) {
    }
}
