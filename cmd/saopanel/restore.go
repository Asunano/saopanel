package main

// saopanel restore: the offline recovery path. It deliberately runs without
// opening the live store: the whole point is that the live file may be
// corrupt. Validation happens before the running panel, the WAL or the
// database is touched.

import (
	"context"
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"saopanel/internal/config"
	"saopanel/internal/paths"
	"saopanel/internal/selfbackup"
)

func runRestoreCmd(args []string) error {
	fs := flag.NewFlagSet("restore", flag.ContinueOnError)
	root := fs.String("root", paths.Root(), "installation root")
	data := fs.String("data", "", "alias of -root")
	cfgPath := fs.String("config", paths.PanelConfig(), "config file used for data_dir")
	from := fs.String("from", "", "backup file to restore")
	recover := fs.Bool("recover", false, "use the newest valid backup when -from is empty")
	force := fs.Bool("force", false, "replace even while a panel is running")
	yes := fs.Bool("yes", false, "do not prompt")
	if err := fs.Parse(args); err != nil {
		return err
	}
	explicitRoot := false
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "root" || f.Name == "data" {
			explicitRoot = true
		}
	})
	if *data != "" {
		*root = *data
		explicitRoot = true
	}
	if !explicitRoot && *cfgPath != "" {
		if cfg, err := config.Load(*cfgPath); err == nil && cfg.DataDir != "" {
			*root = cfg.DataDir
		}
	}
	paths.SetRoot(*root)

	src := *from
	if src != "" {
		abs, err := filepath.Abs(src)
		if err != nil {
			return err
		}
		src = abs
	}
	result, err := selfbackup.Restore(context.Background(), selfbackup.RestoreOptions{
		From: src, Recover: *recover, Force: *force, Yes: *yes,
		DBPath: paths.DB(), StateDir: paths.State(),
		BackupDir:   filepath.Join(paths.Backups(), "panel"),
		AuthKeyPath: paths.AuthKey(),
		Prompt:      os.Stderr, Input: os.Stdin,
	})
	if err != nil {
		return err
	}
	fmt.Printf("restored %s\n", result.Source)
	fmt.Printf("  schema : %s\n", result.Schema)
	fmt.Printf("  bytes  : %d\n", result.Bytes)
	if result.Safety != "" {
		fmt.Printf("  safety : %s\n", result.Safety)
	}
	if result.AuthKey {
		fmt.Println("  auth key: restored")
	}
	fmt.Printf("  database: %s\n", paths.DB())
	return nil
}
