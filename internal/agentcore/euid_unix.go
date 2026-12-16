//go:build !windows

package agentcore

import "os"

// currentEUID is the process's effective uid, so a privileged host operation
// can refuse to run as a normal user before it tries to write anything.
func currentEUID() int {
	return os.Geteuid()
}
