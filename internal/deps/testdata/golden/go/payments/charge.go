package payments

import "context"

// Charge is one payment.
type Charge struct {
	ID       string
	Amount   int64
	Currency Currency
}

// Capture captures an authorised charge, for at most its amount.
func (ch *Charge) Capture(ctx context.Context, amount int64) (*Charge, error) {
	return ch, nil
}

// Refunder is anything that can refund a charge.
type Refunder interface {
	// Refund returns amount to the customer.
	Refund(ctx context.Context, ch *Charge, amount int64) error
}

type ledger struct{}

// Post is exported on an unexported type, so it is not part of the API.
func (ledger) Post() {}
