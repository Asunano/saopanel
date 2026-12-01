package site

// The database half of a site backup. The site module never speaks SQL and
// never imports the database module: the composition root injects a narrow
// service, and every dump is still produced and imported by the existing
// server-first database jobs.

import (
	"context"
	"fmt"
	"sort"
	"time"

	"saopanel/internal/backup"
	sitemodel "saopanel/internal/site"
	"saopanel/pkg/protocol"
)

// DatabaseBackupService is the site module's only database dependency.
type DatabaseBackupService interface {
	DumpSiteDatabase(ctx context.Context, serverID, database, backupName string) (backup.DatabaseSource, error)
	RestoreSiteDatabase(ctx context.Context, serverID, database, charset, dumpPath string,
		size int64, sha string) (backup.DatabaseRestoreResult, error)
	DiscardSiteDatabaseDump(ctx context.Context, serverID, database, backupName string) error
}

func (m *Module) prepareBackupDumps(ctx context.Context, siteID, backupID, archive string,
	bs BackupStore, includeDB bool) ([]backup.DatabaseSource, error) {
	if !includeDB {
		return nil, nil
	}
	dumps, err := m.prepareDatabaseDumps(ctx, siteID, backupID)
	if err != nil {
		_ = bs.MarkBackupFailed(context.Background(), backupID, err.Error(), time.Now().UTC())
		_ = backup.RemoveArtifact(archive)
		return nil, err
	}
	return dumps, nil
}

func (m *Module) prepareDatabaseDumps(ctx context.Context, siteID, backupID string) ([]backup.DatabaseSource, error) {
	if m.deps.Databases == nil {
		return nil, coded(CodeBackupDBUnavailable,
			"this panel has no database backup service")
	}
	bs, err := m.bindingStore()
	if err != nil {
		return nil, err
	}
	rows, err := bs.ListSiteDatabases(ctx, siteID)
	if err != nil {
		return nil, siteDatabaseError(err)
	}
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].ServerID != rows[j].ServerID {
			return rows[i].ServerID < rows[j].ServerID
		}
		return rows[i].DatabaseName < rows[j].DatabaseName
	})
	out := make([]backup.DatabaseSource, 0, len(rows))
	for i, row := range rows {
		name := fmt.Sprintf("site-%s-%02d.sql", backupID, i+1)
		source, dumpErr := m.deps.Databases.DumpSiteDatabase(
			ctx, row.ServerID, row.DatabaseName, name)
		if dumpErr != nil {
			m.discardDatabaseDumps(context.WithoutCancel(ctx), out)
			return nil, databaseDumpError(row, dumpErr)
		}
		out = append(out, source)
	}
	return out, nil
}

func databaseDumpError(row sitemodel.SiteDatabase, err error) error {
	var codedErr interface{ Code() string }
	if asCoded(err, &codedErr) {
		switch codedErr.Code() {
		case "database_admin_required":
			return coded(CodeAdminRequired, err.Error())
		case "database_jobs_unavailable":
			return coded(CodeJobsUnavailable, err.Error())
		}
	}
	return coded(CodeBackupDBFailed,
		fmt.Sprintf("database %s/%s dump failed: %v",
			row.ServerID, row.DatabaseName, err))
}

func (m *Module) discardDatabaseDumps(ctx context.Context, dumps []backup.DatabaseSource) {
	for _, dump := range dumps {
		if err := m.deps.Databases.DiscardSiteDatabaseDump(
			ctx, dump.ServerID, dump.Database, dump.BackupName); err != nil {
			m.log().Warn("site.backup.database_cleanup",
				"server", dump.ServerID, "database", dump.Database, "err", err)
		}
	}
}

func protocolDatabaseDumps(sources []backup.DatabaseSource) []protocol.BackupDatabase {
	out := make([]protocol.BackupDatabase, 0, len(sources))
	for _, source := range sources {
		out = append(out, protocol.BackupDatabase{
			ServerID: source.ServerID, Database: source.Database,
			Engine: source.Engine, Tool: source.Tool, Charset: source.Charset,
			SourcePath: source.SourcePath, BackupName: source.BackupName,
			SizeBytes: source.SizeBytes, SHA256: source.SHA256,
			CreatedAt: source.CreatedAt,
		})
	}
	return out
}

func verifyBackupDatabases(side backup.Manifest, sources []backup.DatabaseSource) error {
	if len(side.Databases) != len(sources) {
		return fmt.Errorf("manifest lists %d database(s), expected %d",
			len(side.Databases), len(sources))
	}
	byKey := make(map[string]backup.DatabaseSource, len(sources))
	for _, source := range sources {
		byKey[source.ServerID+"\x00"+source.Database] = source
	}
	var total int64
	for _, dump := range side.Databases {
		source, ok := byKey[dump.ServerID+"\x00"+dump.Database]
		if !ok || source.SizeBytes != dump.SizeBytes || source.SHA256 != dump.SHA256 {
			return fmt.Errorf("manifest database %s/%s does not match its dump",
				dump.ServerID, dump.Database)
		}
		total += dump.SizeBytes
	}
	if total != side.DatabaseBytes {
		return fmt.Errorf("manifest database byte count does not match")
	}
	return nil
}

func (m *Module) enrichBackupMeta(meta *sitemodel.BackupMeta) {
	if meta == nil || meta.Path == "" {
		return
	}
	side, err := backup.ReadSidecar(meta.Path)
	if err != nil {
		return
	}
	meta.DBIncluded = side.DBIncluded
	meta.DatabaseBytes = side.DatabaseBytes
	meta.Databases = make([]sitemodel.BackupDatabase, 0, len(side.Databases))
	for _, dump := range side.Databases {
		meta.Databases = append(meta.Databases, sitemodel.BackupDatabase{
			ServerID: dump.ServerID, DatabaseName: dump.Database,
			Engine: dump.Engine, Tool: dump.Tool, Charset: dump.Charset,
			SizeBytes: dump.SizeBytes, SHA256: dump.SHA256, CreatedAt: dump.CreatedAt,
		})
	}
}

type databaseRestoreOutcome struct {
	Results     []backup.DatabaseRestoreResult
	AnyRestored bool
	Err         error
	Warnings    []string
}

func (m *Module) restoreBackupDatabases(ctx context.Context, siteID, staging string,
	manifest backup.Manifest) databaseRestoreOutcome {
	if len(manifest.Databases) == 0 {
		return databaseRestoreOutcome{}
	}
	if m.deps.Databases == nil {
		return databaseRestoreOutcome{
			Err: coded(CodeBackupDBUnavailable, "this panel has no database backup service"),
		}
	}
	out := databaseRestoreOutcome{
		Results: make([]backup.DatabaseRestoreResult, 0, len(manifest.Databases)),
	}
	for i, dump := range manifest.Databases {
		path, err := backup.StagingDatabasePath(staging, dump.Entry)
		if err != nil {
			out.Err = err
			return out
		}
		result, err := m.deps.Databases.RestoreSiteDatabase(
			ctx, dump.ServerID, dump.Database, dump.Charset,
			path, dump.SizeBytes, dump.SHA256)
		if err != nil {
			result = backup.DatabaseRestoreResult{
				ServerID: dump.ServerID, Database: dump.Database,
				State: "failed", Message: err.Error(),
			}
			out.Results = append(out.Results, result)
			out.Err = err
			m.markSkippedDatabases(&out, manifest.Databases[i+1:])
			return out
		}
		if result.OK {
			out.AnyRestored = true
		}
		out.Results = append(out.Results, result)
		if !result.OK {
			out.Err = fmt.Errorf("database %s/%s restore failed: %s",
				dump.ServerID, dump.Database, result.Message)
			m.markSkippedDatabases(&out, manifest.Databases[i+1:])
			return out
		}
	}
	out.Warnings = m.restoreDatabaseBindings(ctx, siteID, manifest.Databases)
	return out
}

func (m *Module) restoreDatabaseBindings(ctx context.Context, siteID string,
	dumps []backup.DatabaseDump) []string {
	if m.deps.Bindings == nil || len(dumps) == 0 {
		return nil
	}
	rows, err := m.deps.Bindings.ListSiteDatabases(ctx, siteID)
	if err != nil {
		return []string{"database bindings could not be read after restore: " + err.Error()}
	}
	have := make(map[string]bool, len(rows))
	for _, row := range rows {
		have[row.ServerID+"\x00"+row.DatabaseName] = true
	}
	warnings := make([]string, 0)
	for _, dump := range dumps {
		key := dump.ServerID + "\x00" + dump.Database
		if have[key] {
			continue
		}
		databaseID := dump.ServerID + ":" + dump.Database
		if _, err := m.deps.Bindings.BindSiteDatabase(
			ctx, siteID, dump.ServerID, databaseID, ""); err != nil {
			warnings = append(warnings, fmt.Sprintf(
				"database %s/%s restored but binding failed: %v",
				dump.ServerID, dump.Database, err))
		}
	}
	return warnings
}

func (m *Module) markSkippedDatabases(out *databaseRestoreOutcome, dumps []backup.DatabaseDump) {
	for _, dump := range dumps {
		out.Results = append(out.Results, backup.DatabaseRestoreResult{
			ServerID: dump.ServerID, Database: dump.Database, State: "skipped",
			Message: "not attempted because an earlier database restore failed",
		})
	}
}
