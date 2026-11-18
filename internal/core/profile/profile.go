// Package profile is the single source of truth for the two memory profiles
// (01 §1.2, 05 §M0-5). A profile is a set of numbers, not a behaviour switch:
// callers apply the fields they own (GC target, sampling cadence, ring size)
// so the panel and the agent can never drift apart on what "tiny" means.
package profile

import "time"

// Profile is one deployment profile.
type Profile struct {
	// Name is used in logs and measurements ("standard" / "tiny").
	Name string
	// Tiny is true for the low-memory profile.
	Tiny bool
	// SampleEvery is how often a node publishes a full metrics snapshot. The
	// heartbeat stays at 10s: liveness and metrics have different costs.
	SampleEvery time.Duration
	// RingPoints is the in-memory cap per metric. 720 points at 60s is 12h of
	// live charts without an unbounded slice (01 §1.2 row 5).
	RingPoints int
	// History enables persistent metric history. Tiny turns it off: a 1C1G box
	// keeps the ring in memory and writes nothing to disk. M0 has no history
	// store yet; the flag is the gate the monitor module must honour in M1.
	History bool
	// GOGC is the soft heap target.
	GOGC int
	// MemLimit is GOMEMLIMIT in bytes.
	MemLimit int64
	// MaxProcs caps GOMAXPROCS. Zero leaves the runtime default. Tiny caps it
	// because per-P runtime state is real RSS on a many-core build host, while
	// the deployment target has one or two cores.
	MaxProcs int
}

const MiB = int64(1) << 20

// Panel returns the control-plane profile.
func Panel(tiny bool) Profile {
	if tiny {
		return Profile{
			Name:        "tiny",
			Tiny:        true,
			SampleEvery: 60 * time.Second,
			RingPoints:  720,
			History:     false,
			GOGC:        25,
			MemLimit:    48 * MiB,
			MaxProcs:    2,
		}
	}
	return Profile{
		Name:        "standard",
		SampleEvery: 10 * time.Second,
		RingPoints:  720,
		History:     true,
		GOGC:        50,
		MemLimit:    64 * MiB,
	}
}

// Agent returns the node-executor profile. Its budget is smaller because an
// agent only collects /proc and answers tool calls.
func Agent(tiny bool) Profile {
	if tiny {
		return Profile{
			Name:        "tiny",
			Tiny:        true,
			SampleEvery: 60 * time.Second,
			RingPoints:  0, // the agent keeps no history at all
			History:     false,
			GOGC:        25,
			MemLimit:    20 * MiB,
			MaxProcs:    1,
		}
	}
	return Profile{
		Name:        "standard",
		Tiny:        false,
		SampleEvery: 10 * time.Second,
		RingPoints:  0,
		History:     false,
		GOGC:        40,
		MemLimit:    32 * MiB,
		MaxProcs:    1,
	}
}
