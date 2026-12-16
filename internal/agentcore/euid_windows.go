//go:build windows

package agentcore

// Windows has no effective uid; a positive check refuses host operations that
// need root before the value matters.
func currentEUID() int {
	return -1
}
