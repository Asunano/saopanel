//go:build windows

package security

// diskUsage is unavailable on Windows: the panel targets Linux, and a Windows
// checkout must still compile for the unit tests that do not touch a host.
func diskUsage(path string) DiskStatus {
	return DiskStatus{
		Available: false,
		Path:      path,
		Reason:    "disk usage is only implemented on Linux",
	}
}

func diskSeverity(float64) string { return SeverityInfo }
