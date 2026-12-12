package lspattach

import (
	"context"
	"net"
	"time"
)

// dial connects to a server the user named: a unix socket or a loopback port.
// It never starts anything.
func dial(ctx context.Context, network, address string) (net.Conn, error) {
	if dl, ok := ctx.Deadline(); ok {
		return net.DialTimeout(network, address, max(time.Millisecond, time.Until(dl)))
	}
	return net.Dial(network, address)
}
