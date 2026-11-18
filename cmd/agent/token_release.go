//go:build !dev

package main

import "flag"

// registerTokenFlag is a no-op in release builds: `-token` does not exist, so
// an operator cannot put a credential into argv by accident.
func registerTokenFlag(fs *flag.FlagSet) *string {
	_ = fs
	return nil
}
