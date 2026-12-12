package pay

import "example.com/golden/util"

// Charge takes a payment.
func Charge(amount float64) float64 {
	util.Audit("charge")
	return util.Round(amount)
}

// Refund returns a payment.
func Refund(amount float64) float64 {
	util.Audit("refund")
	return Charge(-amount)
}
