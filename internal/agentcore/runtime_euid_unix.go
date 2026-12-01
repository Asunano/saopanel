//go:build !windows

package agentcore

import "os"

func currentEUID() int {
	return os.Geteuid()
}
