//go:build windows

package agentcore

// Windows never reaches the nginx takeover path; the platform check rejects it
// before the effective uid matters.
func currentEUID() int {
	return -1
}
