// Package download stands in for internal/download, where clients are built.
package download

import "net/http"

var client = &http.Client{}

func get(url string) (*http.Response, error) { return client.Get(url) }
