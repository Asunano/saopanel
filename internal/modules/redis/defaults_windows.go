//go:build windows

package redis

// The panel runs on Linux. This fallback only lets the package's tests build
// on a Windows workstation; production wiring must pass Deps.DataDir.
func defaultDataDir() string { return "" }
