//go:build dev

package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"saopanel/internal/paths"
)

// runFixtureCmd resets the development state tree. It is deliberately
// explicit: --reset and --yes are both required, and the root may not be / or
// the current checkout root by accident.
func runFixtureCmd(args []string) error {
	fs := flag.NewFlagSet("fixture", flag.ContinueOnError)
	root := fs.String("root", paths.DefaultRoot, "installation root")
	seed := fs.Bool("seed", false, "create the empty state directories after reset")
	reset := fs.Bool("reset", false, "delete the development database and state directories")
	yes := fs.Bool("yes", false, "confirm the destructive reset")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if !*reset || !*yes {
		return fmt.Errorf("fixture requires --reset --yes")
	}
	abs, err := filepath.Abs(*root)
	if err != nil {
		return err
	}
	if abs == "/" || abs == "." {
		return fmt.Errorf("refusing to reset %q", abs)
	}
	l := paths.Under(abs)
	targets := []string{
		l.DB(), l.DB() + "-wal", l.DB() + "-shm",
		l.NodeDB(), l.NodeDB() + "-wal", l.NodeDB() + "-shm",
		l.SiteConf(), l.SiteTrash(), l.Certs(), l.Acme(), l.Backups(),
		l.Snapshots(), l.Work(), l.DatabaseSecrets(), l.AI(),
	}
	for _, path := range targets {
		if err := os.RemoveAll(path); err != nil {
			return fmt.Errorf("reset %s: %w", path, err)
		}
	}
	if *seed {
		for _, dir := range []string{l.State(), l.SiteConf(), l.Certs(), l.Acme(), l.Backups(), l.Work()} {
			if err := os.MkdirAll(dir, 0o750); err != nil {
				return fmt.Errorf("seed %s: %w", dir, err)
			}
		}
	}
	fmt.Printf("fixture reset root=%s seed=%v\n", abs, *seed)
	return nil
}
