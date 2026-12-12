public with sharing class OrderService {
    public static final Integer MAX_LINES = 50;
    private Integer count;

    public OrderService() {
        count = 0;
    }

    public Decimal total(List<Decimal> prices) {
        Decimal sum = 0;
        for (Decimal p : prices) {
            sum += p;
        }
        return round(sum);
    }

    private Decimal round(Decimal value) {
        return value.setScale(2);
    }

    public interface Pricing {
        Decimal price(String sku);
    }

    public enum Status { OPEN, CLOSED }
}
