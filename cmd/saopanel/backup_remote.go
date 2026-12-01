package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"path/filepath"
	"time"

	backuppkg "saopanel/internal/backup"
	"saopanel/internal/config"
	"saopanel/internal/paths"
)

func runBackupCmd(args []string) error {
	if len(args) < 2 || args[0] != "remote" {
		return fmt.Errorf("usage: saopanel backup remote <test|status> [-config file] [-root dir]")
	}
	sub := args[1]
	if sub != "test" && sub != "status" {
		return fmt.Errorf("unknown backup remote command %q", sub)
	}
	fs := flag.NewFlagSet("backup remote "+sub, flag.ContinueOnError)
	root := fs.String("root", "", "installation root")
	configPath := fs.String("config", "", "panel.yaml path")
	if err := fs.Parse(args[2:]); err != nil {
		return err
	}
	path := *configPath
	if path == "" {
		if *root == "" {
			path = paths.PanelConfig()
		} else {
			path = paths.Under(*root).PanelConfig()
		}
	}
	cfg, err := config.Load(path)
	if err != nil {
		return err
	}
	rootDir := *root
	if rootDir == "" {
		rootDir = cfg.DataDir
	}
	local := filepath.Join(paths.Under(rootDir).State(), "backups", "remote")
	st := cfg.Backup.Remote.StorageConfig(local)
	status := st.Status()
	if sub == "status" || !st.Enabled {
		raw, _ := json.MarshalIndent(status, "", "  ")
		fmt.Println(string(raw))
		if sub == "test" {
			return fmt.Errorf("backup remote storage is not enabled")
		}
		return nil
	}
	remote, err := backuppkg.NewRemote(st)
	if err != nil {
		return err
	}
	if remote == nil {
		return fmt.Errorf("backup remote storage is not configured")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	key := "test/" + time.Now().UTC().Format("20060102T150405.000000000") + ".txt"
	if err := remote.TestConnection(ctx, key); err != nil {
		return fmt.Errorf("backup remote test failed: %w", err)
	}
	raw, _ := json.MarshalIndent(status, "", "  ")
	fmt.Println(string(raw))
	fmt.Println("backup remote test: ok")
	return nil
}
