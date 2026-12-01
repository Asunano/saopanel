//go:build !unix

package selfbackup

// pidAlive has no portable implementation on Windows; the heartbeat is the
// signal there. Returning false avoids a false "running" that would block a
// legitimate disaster recovery after a crash.
func pidAlive(int) bool { return false }
