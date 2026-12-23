package db

import "testing"

func TestORMDoctrineFixture(t *testing.T) {
	checkSummary(t, "Order.php", string(fixture(t, "Order.php")), []string{
		"9 doctrine.entity DDL shop_orders certain",
		"17 doctrine.entity DDL order_line",
		"25 doctrine.entity DDL invoices certain",
		"33 doctrine.find READ shop_orders certain",
		"38 doctrine.findBy READ order_line",
	})
	checkSummary(t, "Order_plain.php", string(fixture(t, "Order_plain.php")), nil)
}
