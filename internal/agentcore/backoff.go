package agentcore

import (
	"math/rand/v2"
	"time"
)

// jitter spreads reconnects so a panel restart does not produce a thundering
// herd of agents dialling in the same millisecond. Full-half jitter: the delay
// is uniform in [d/2, d], which keeps the 1s→30s envelope while decorrelating
// peers.
func jitter(d time.Duration) time.Duration {
	if d <= 0 {
		return minBackoff
	}
	half := int64(d / 2)
	if half <= 0 {
		return d
	}
	return time.Duration(half + rand.Int64N(half+1))
}
