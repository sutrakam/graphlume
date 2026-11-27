// Package payments is a fixture SDK for the deps.db Go golden.
package payments

import (
	"context"
	"net/http"
	"time"
)

// DefaultTimeout bounds one API call.
const DefaultTimeout = 30 * time.Second

// Currencies the API accepts.
const (
	// USD is the US dollar.
	USD Currency = "usd"
	// EUR is the euro.
	EUR Currency = "eur"
	gbp Currency = "gbp"
)

// Currency is an ISO 4217 code in lower case.
type Currency string

// DefaultClient is used by the package-level helpers.
var DefaultClient = NewClient("", nil)

// Client calls the payments API.
//
// It is safe for concurrent use.
type Client struct {
	key  string
	http *http.Client
}

// NewClient makes a client with an API key. A nil http client uses
// http.DefaultClient.
func NewClient(key string, hc *http.Client) *Client {
	return &Client{key: key, http: hc}
}

// Charge creates a charge and captures it unless opts says otherwise.
func (c *Client) Charge(
	ctx context.Context,
	amount int64,
	currency Currency,
	opts ...ChargeOption,
) (*Charge, error) {
	return &Charge{Amount: amount, Currency: currency}, nil
}

//go:noinline
func (c *Client) do(ctx context.Context, path string) error { return nil }

/*
Ping checks that the API answers.
It costs nothing.
*/
func (c *Client) Ping(ctx context.Context) error { return c.do(ctx, "/ping") }

// ChargeOption changes how Charge behaves.
type ChargeOption func(*chargeOptions)

type chargeOptions struct{ capture bool }

// WithoutCapture authorises the charge and leaves it to Capture.
func WithoutCapture() ChargeOption { return func(o *chargeOptions) { o.capture = false } }

// Page is one page of a list call.
type Page[T any] struct {
	Items []T
	Next  string
}

// List pages through a collection.
func List[T any](ctx context.Context, c *Client, path string) (*Page[T], error) {
	return &Page[T]{}, nil
}
