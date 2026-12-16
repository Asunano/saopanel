package cron

// P9-2 M-4: the database_backup task's parameter rules. They are separate from
// the path-based types because the payload names registry ids, not host paths;
// the agent resolves the ids against its own catalogue at run time.

import (
	"fmt"
	"strings"
)

// normalizeDatabaseBackup validates the one task type that names a database
// target instead of a path. At least one id is required; a schema id implies
// its server, so an instance task names server_id/app_id and a schema task may
// name only database_id. Keep is the number of cron-created archives retained.
func normalizeDatabaseBackup(p Params) (Params, error) {
	appID := strings.TrimSpace(p.AppID)
	serverID := strings.TrimSpace(p.ServerID)
	databaseID := strings.TrimSpace(p.DatabaseID)
	if appID == "" && serverID == "" && databaseID == "" {
		return Params{}, fmt.Errorf("database_backup needs an app_id, server_id or database_id")
	}
	for field, value := range map[string]string{
		"app_id": appID, "server_id": serverID, "database_id": databaseID,
	} {
		if err := validCronID(field, value); err != nil {
			return Params{}, err
		}
	}
	if p.Keep == 0 {
		p.Keep = DefaultKeep
	}
	if p.Keep < 1 || p.Keep > 30 {
		return Params{}, fmt.Errorf("keep must be 1..30")
	}
	return Params{Type: p.Type, AppID: appID, ServerID: serverID,
		DatabaseID: databaseID, Keep: p.Keep}, nil
}

// validCronID keeps one target id path-free. The empty string is allowed: a
// schema task may name only its database, and an instance task only its server.
func validCronID(field, id string) error {
	if id == "" {
		return nil
	}
	if strings.ContainsAny(id, `/\`) || id == "." || id == ".." || strings.Contains(id, "..") {
		return fmt.Errorf("%s %q is not a valid id", field, id)
	}
	if len(id) > 128 {
		return fmt.Errorf("%s is longer than 128 bytes", field)
	}
	return nil
}
