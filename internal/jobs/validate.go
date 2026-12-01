package jobs

// Validators for the two payloads that are not an app: a scheduled task and a
// site backup. Kept beside types.go so neither file crosses the line budget.

import (
	"encoding/hex"
	"fmt"
	"strings"

	cronpkg "saopanel/internal/cron"
	"saopanel/pkg/protocol"
)

func validateCronSpec(s *Spec) error {
	if s.Cron != nil {
		if s.Cron.Type == "" || s.Cron.Type == "shell" {
			return fmt.Errorf("%w: a typed cron_run needs a non-shell type", ErrBadSpec)
		}
		if len(s.Command) != 0 {
			return fmt.Errorf("%w: a typed cron_run must not also carry an argv", ErrBadSpec)
		}
		if _, err := cronpkg.NormalizeParams(*s.Cron); err != nil {
			return fmt.Errorf("%w: %v", ErrBadSpec, err)
		}
	} else if len(s.Command) == 0 {
		return fmt.Errorf("%w: cron_run needs a command", ErrBadSpec)
	}
	if len(s.Command) > 32 {
		return fmt.Errorf("%w: cron_run takes at most 32 arguments", ErrBadSpec)
	}
	for _, a := range s.Command {
		if len(a) > 1024 || strings.ContainsRune(a, 0) {
			return fmt.Errorf("%w: an argument is too long or has a NUL", ErrBadSpec)
		}
	}
	switch s.RunAs {
	case "", RunAsService, RunAsRoot:
	default:
		return fmt.Errorf("%w: run_as must be saopanel or root", ErrBadSpec)
	}
	return nil
}

func validateBackup(kind Kind, b *protocol.BackupRun) error {
	if b == nil {
		return fmt.Errorf("%w: %s needs a backup payload", ErrBadSpec, kind)
	}
	if b.ID == "" || b.SiteID == "" {
		return fmt.Errorf("%w: backup id and site id are required", ErrBadSpec)
	}
	if kind == KindSiteBackup {
		if b.SiteJSON == "" || b.Root == "" {
			return fmt.Errorf("%w: site backup needs site_json and root", ErrBadSpec)
		}
		if err := validateBackupDumps(b.Databases); err != nil {
			return err
		}
	} else if b.Archive == "" || b.Staging == "" {
		return fmt.Errorf("%w: %s needs archive and staging", ErrBadSpec, kind)
	}
	for field, path := range map[string]string{
		"archive": b.Archive, "root": b.Root, "staging": b.Staging,
	} {
		if path == "" {
			continue
		}
		if err := absolute(field, path); err != nil {
			return err
		}
	}
	return nil
}

func validateBackupDumps(dumps []protocol.BackupDatabase) error {
	seen := map[string]bool{}
	for _, dump := range dumps {
		if strings.TrimSpace(dump.ServerID) == "" || strings.TrimSpace(dump.Database) == "" {
			return fmt.Errorf("%w: database dump needs a server id and database name", ErrBadSpec)
		}
		if err := absolute("database source", dump.SourcePath); err != nil {
			return err
		}
		if dump.SizeBytes <= 0 {
			return fmt.Errorf("%w: database dump %s/%s is empty", ErrBadSpec, dump.ServerID, dump.Database)
		}
		if len(dump.SHA256) != 64 {
			return fmt.Errorf("%w: database dump %s/%s has an invalid digest", ErrBadSpec, dump.ServerID, dump.Database)
		}
		if _, err := hex.DecodeString(dump.SHA256); err != nil {
			return fmt.Errorf("%w: database dump %s/%s has an invalid digest", ErrBadSpec, dump.ServerID, dump.Database)
		}
		key := dump.ServerID + "\x00" + dump.Database
		if seen[key] {
			return fmt.Errorf("%w: database %s/%s appears twice", ErrBadSpec, dump.ServerID, dump.Database)
		}
		seen[key] = true
	}
	return nil
}
