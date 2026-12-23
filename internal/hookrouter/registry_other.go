//go:build !windows

package hookrouter

// registryPolicy: there is no registry here.
func registryPolicy() bool { return false }
