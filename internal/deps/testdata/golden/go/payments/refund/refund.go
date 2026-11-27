// Package refund refunds charges.
package refund

import "context"

// Reason says why money went back.
type Reason int

// Refund reasons.
const (
	Duplicate Reason = iota + 1
	Fraudulent
)

// New refunds amount of the charge with id chargeID.
func New(ctx context.Context, chargeID string, amount int64, reason Reason) error { return nil }
