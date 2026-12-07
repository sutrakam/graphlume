// Package network plants outbound clients outside the download package.
package network

import (
	"context"
	"crypto/tls"
	"net"
	"net/http"
)

var shared = &http.Client{} // want

func planted(ctx context.Context, url string) {
	_, _ = http.Get(url)                                   // want
	_, _ = http.Post(url, "text/plain", nil)               // want
	_, _ = http.DefaultClient.Get(url)                     // want
	_ = &http.Transport{}                                  // want
	_, _ = net.Dial("tcp", "example.com:80")               // want
	_, _ = tls.Dial("tcp", "example.com:443", nil)         // want
	_, _ = (&net.Dialer{}).DialContext(ctx, "tcp", "x:80") // want
	_ = new(http.Client)                                   // want
	var d net.Dialer                                       // want
	_ = d
}

func clean(c *http.Client, url string) {
	req, _ := http.NewRequest(http.MethodGet, url, nil)
	_, _ = c.Do(req)
	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	_ = &http.Server{}
	_ = ln
	var pc *http.Client
	_ = pc
}
