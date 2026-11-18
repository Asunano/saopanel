//go:build dev

package main

import "flag"

// registerTokenFlag exists only in dev builds. Production never accepts a
// token on the command line: argv is world-readable through ps and lands in
// shell history, so the token must come from /etc/saopanel/agent.token (0600)
// or from a 0600 config file.
func registerTokenFlag(fs *flag.FlagSet) *string {
	return fs.String("token", "", "node token (dev builds only; production reads -token-file)")
}
