//go:build !linux

package process

import "time"

// ApplyLimits is a no-op outside Linux; the panel only ships Linux units.
func ApplyLimits(time.Duration, int) error { return nil }
