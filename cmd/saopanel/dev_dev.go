//go:build dev

package main

import "flag"

// registerDevFlags is only compiled into dev builds (`go build -tags dev`).
// Release binaries do not contain the flag at all, so `saopanel -dev` fails
// with "flag provided but not defined" instead of silently disabling auth.
func registerDevFlags(fs *flag.FlagSet) *bool {
	return fs.Bool("dev", false, "dev mode: disable auth, bind loopback only (dev builds only)")
}
