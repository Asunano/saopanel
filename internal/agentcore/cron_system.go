package agentcore

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"saopanel/internal/core/cronrepo"
)

// cronDropinPath is /etc/cron.d's file for system-backed tasks. It is a
// variable so tests can point it at a temp dir; production never changes it.
var cronDropinPath = "/etc/cron.d/saopanel"

// cronSystemUser is the account the drop-in uses when a task leaves RunAs
// empty. It matches the panel service account.
const cronSystemUser = "saopanel"

// syncSystemCron rewrites the root-owned cron.d drop-in from the system-backed
// shell tasks. Typed tasks are rejected at the API because crond can only run a
// shell line; the internal backend remains their executor.
func (s *APIServer) syncSystemCron(ctx context.Context) error {
	if s.cron == nil {
		return nil
	}
	rows, err := s.cron.List(ctx)
	if err != nil {
		return fmt.Errorf("list cron tasks: %w", err)
	}
	var body strings.Builder
	body.WriteString("SHELL=/bin/sh\nPATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin\n")
	n := 0
	for _, t := range rows {
		if t.Backend != cronrepo.BackendSystem || !t.Enabled {
			continue
		}
		line, err := systemCronLine(t)
		if err != nil {
			return err
		}
		body.WriteString(line + "\n")
		n++
	}
	if n == 0 {
		if err := os.Remove(cronDropinPath); err != nil && !os.IsNotExist(err) {
			return fmt.Errorf("remove cron drop-in: %w", err)
		}
		return nil
	}
	dir := filepath.Dir(cronDropinPath)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create cron.d: %w", err)
	}
	tmp, err := os.CreateTemp(dir, ".saopanel-*")
	if err != nil {
		return fmt.Errorf("create cron drop-in: %w", err)
	}
	name := tmp.Name()
	defer os.Remove(name)
	if _, err := tmp.WriteString(body.String()); err != nil {
		tmp.Close()
		return fmt.Errorf("write cron drop-in: %w", err)
	}
	if err := tmp.Chmod(0o644); err != nil {
		tmp.Close()
		return fmt.Errorf("chmod cron drop-in: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close cron drop-in: %w", err)
	}
	if err := os.Rename(name, cronDropinPath); err != nil {
		return fmt.Errorf("install cron drop-in: %w", err)
	}
	return nil
}

// systemCronLine builds one /etc/cron.d line: expression, user, command.
func systemCronLine(t cronrepo.Task) (string, error) {
	if strings.ContainsAny(t.ID+t.Expr+t.Command+t.RunAs, "\r\n\x00") {
		return "", fmt.Errorf("cron task %s contains a newline or NUL", t.ID)
	}
	if strings.ContainsAny(t.ID, " \t%") || t.ID == "" {
		return "", fmt.Errorf("cron task id %q cannot be used in cron.d", t.ID)
	}
	if t.Type != "" && t.Type != "shell" {
		return "", fmt.Errorf("cron task %s: system backend supports shell tasks only", t.ID)
	}
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(t.Expr)), "@every") {
		return "", fmt.Errorf("cron task %s: @every is not supported by cron.d", t.ID)
	}
	runAs := strings.TrimSpace(t.RunAs)
	if runAs == "" {
		runAs = cronSystemUser
	}
	command := strings.ReplaceAll(t.Command, "%", "\\%")
	return t.Expr + " " + runAs + " " + command + " # saopanel:" + t.ID, nil
}

func validateSystemCron(w http.ResponseWriter, rid string, task cronrepo.Task) bool {
	if task.Backend != cronrepo.BackendSystem {
		return true
	}
	if _, err := systemCronLine(task); err != nil {
		writeCronArgs(w, rid, err.Error())
		return false
	}
	return true
}

func (s *APIServer) syncSystemCronOrError(w http.ResponseWriter, r *http.Request, rid string) bool {
	if err := s.syncSystemCron(r.Context()); err != nil {
		writeAPIError(w, http.StatusInternalServerError, "internal", err.Error(), rid)
		return false
	}
	return true
}
