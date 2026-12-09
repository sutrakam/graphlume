package config

import (
	"fmt"
	"strings"
)

// The optional families index.capture selects. Each trades index size for
// the answers that need it.
const (
	// CaptureFields keeps field nodes (struct, class and object members).
	CaptureFields = "fields"
	// CaptureIO keeps what code does with the outside world: table reads and
	// writes, event publications and subscriptions, and outbound HTTP calls.
	CaptureIO = "io"
)

// CaptureGroups is every name index.capture accepts.
var CaptureGroups = []string{CaptureFields, CaptureIO}

// CaptureEnabled reports whether the index keeps a family. With index.capture
// unset every family is kept.
func (c Config) CaptureEnabled(group string) bool {
	if c.Capture == nil {
		return true
	}
	for _, g := range c.Capture {
		if g == group {
			return true
		}
	}
	return false
}

func validateCapture(list []string) error {
	for _, g := range list {
		known := false
		for _, k := range CaptureGroups {
			if g == k {
				known = true
			}
		}
		if !known {
			return fmt.Errorf("index.capture %q: want one of %s", g, strings.Join(CaptureGroups, ", "))
		}
	}
	return nil
}
