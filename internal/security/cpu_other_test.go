//go:build !unix

package security

import (
	"testing"
	"time"
)

func cpuTime(t *testing.T) time.Duration {
	t.Helper()
	t.Skip("no processor time here")
	return 0
}
