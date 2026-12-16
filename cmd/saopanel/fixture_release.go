//go:build !dev

package main

import "errors"

// runFixtureCmd is dev-only: release builds must not ship a command that
// deletes a development database and site state.
func runFixtureCmd([]string) error {
	return errors.New("fixture is only available in a -tags dev build")
}
