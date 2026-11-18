//go:build !dev

package main

import "flag"

// registerDevFlags is a no-op in release builds: -dev must not exist there.
func registerDevFlags(fs *flag.FlagSet) *bool {
	_ = fs
	return nil
}
