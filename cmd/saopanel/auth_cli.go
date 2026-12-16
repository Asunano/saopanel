package main

// `saopanel auth reset-password` is the takeover recovery path. The panel
// stores only argon2id hashes, so an operator who lost every account cannot
// recover a password from the database; the process owner can, however, prove
// host control by running as root. This command uses that proof to install a
// one-time temporary password, revoke every session and force a rotation on the
// next login.
//
// The temporary password is printed exactly once. It is never written to the
// database, the config, the unit journal or the audit extra fields.

import (
	"context"
	"flag"
	"fmt"
	"os"
	"time"

	"saopanel/internal/auth"
	"saopanel/internal/config"
	"saopanel/internal/core/store"
	"saopanel/internal/paths"
)

func runAuthCmd(args []string) error {
	if len(args) == 0 || args[0] != "reset-password" {
		return fmt.Errorf("usage: saopanel auth reset-password --username <name> [-root <dir>]")
	}
	fs := flag.NewFlagSet("auth reset-password", flag.ContinueOnError)
	root := fs.String("root", paths.Root(), "installation root")
	data := fs.String("data", "", "alias of -root")
	cfgPath := fs.String("config", paths.PanelConfig(), "config file used for data_dir")
	username := fs.String("username", "", "account to recover")
	if err := fs.Parse(args[1:]); err != nil {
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

	// Root is the whole authorization for this operation. Saying so before the
	// database is opened keeps a mistaken sudo-less run from applying
	// migrations or touching state.
	if os.Geteuid() != 0 {
		return fmt.Errorf("auth reset-password must run as root")
	}
	name := *username
	if name == "" {
		return fmt.Errorf("usage: saopanel auth reset-password --username <name> [-root <dir>]")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	db, err := store.Open(ctx, paths.DB())
	if err != nil {
		return fmt.Errorf("open store: %w", err)
	}
	defer db.Close()
	svc := auth.New(db.SQL())
	password, err := svc.ResetPasswordAsRoot(ctx, name)
	if err != nil {
		return err
	}
	// stdout only: a unit or a wrapper that captures logs must not also capture
	// the credential.
	fmt.Printf("temporary password for %s: %s\n", name, password)
	fmt.Println("two-factor cleared; all sessions revoked; the account must change this password after login")
	return nil
}
