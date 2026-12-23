package order

import (
	"example.com/golden/pay"
	"example.com/golden/util"
)

// Order is a customer order.
type Order struct{ Total float64 }

// Place charges the order.
func (o *Order) Place() float64 {
	util.Audit("place")
	return pay.Charge(o.Total)
}

// Cancel refunds the order.
func (o *Order) Cancel() float64 {
	return pay.Refund(o.Total)
}
