// Package listenhost plants server binds without an explicit host.
package listenhost

import (
	"context"
	"net"
	"net/http"
)

const allInterfaces = ":7000"

const loopback = "127.0.0.1:7000"

func planted(ctx context.Context, addr string) {
	_, _ = net.Listen("tcp", ":8080")                   // want
	_, _ = net.Listen("tcp", allInterfaces)             // want
	_, _ = net.Listen("tcp", "0.0.0.0:8080")            // want
	_, _ = net.Listen("tcp", "[::]:8080")               // want
	_, _ = net.Listen("tcp", addr)                      // want
	_, _ = net.ListenPacket("udp", ":53")               // want
	_ = http.ListenAndServe(":80", nil)                 // want
	_ = http.ListenAndServeTLS(addr, "c", "k", nil)     // want
	_ = &http.Server{Addr: ":9090"}                     // want
	_ = &http.Server{Addr: addr}                        // want
	_, _ = net.ListenTCP("tcp", nil)                    // want
	_, _ = net.ListenTCP("tcp", &net.TCPAddr{Port: 80}) // want
	var lc net.ListenConfig
	_, _ = lc.Listen(ctx, "tcp", ":0") // want
}

func clean(ctx context.Context, h http.Handler) {
	_, _ = net.Listen("tcp", "127.0.0.1:0")
	_, _ = net.Listen("tcp", loopback)
	_, _ = net.Listen("tcp", "[::1]:8080")
	_, _ = net.Listen("tcp", "localhost:8080")
	_ = http.ListenAndServe("127.0.0.1:80", h)
	_ = &http.Server{Handler: h}
	_ = &http.Server{Addr: loopback, Handler: h}
	var lc net.ListenConfig
	_, _ = lc.Listen(ctx, "tcp", "127.0.0.1:0")
	_, _ = net.Dial("tcp", ":80")
}
