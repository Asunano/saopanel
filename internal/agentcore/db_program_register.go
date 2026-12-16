package agentcore

// P9-2 §3.1.1: the install half of a database program. An app-store install of
// MariaDB or PostgreSQL is not only a ledger row: the database page's card, its
// schemas, accounts, grants and backups all need a registry server, and the
// registry server needs an admin DSN. This file creates both, once, right after
// the install job's scope reported success.
//
// The rules that make it safe to run on every install, upgrade and start:
//
//   - The server id is the app id, so a reinstall updates one row instead of
//     adding a second. A row whose definition did not change is not written at
//     all, so resource_version (and every cached ETag) stays put.
//   - A row the operator adopted or registers read-only is never touched. The
//     program card then links to it, which is the "existing server" flow P9-2
//     keeps in the advanced section.
//   - The credential is only written when the row has none. An existing secret
//     file is the credential lifecycle's source of truth; re-running the hook
//     must not rotate it out from under a working session.
//   - A failure never leaves an orphan: the row is written before the secret,
//     and a secret written for a row this call created is removed again when
//     the row update fails. The DB engine itself is never changed here.
//
// The install job's own success is not tied to this hook. An app that installed
// and started but could not be linked is still a working app; the failure is a
// job log line and the card's admin_connection="required", which is exactly the
// state the explicit initialize action exists for.

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	"saopanel/internal/appstore/manifest"
	"saopanel/internal/core/databaserepo"
	"saopanel/internal/paths"
)

const (
	// databaseProgramSocketWait bounds the wait for an engine's socket after the
	// install job returned. A service manager reports "started" before mysqld has
	// created its socket, so one look would often be too early; the job is
	// already minutes long, and ten seconds of polling is cheap next to a card
	// that cannot be managed.
	databaseProgramSocketWait = 10 * time.Second
	// databaseProgramSocketPoll is the interval of that wait.
	databaseProgramSocketPoll = 250 * time.Millisecond
	// databaseProgramDirMaxEntries bounds one socket-directory scan. The
	// directories are the engine's own narrow run directories, not user trees.
	databaseProgramDirMaxEntries = 256
	// databaseProgramCredentialMaxBytes bounds one package-provided credential
	// file. A longer file is a dump or a config, not a password.
	databaseProgramCredentialMaxBytes = 4096
)

// databaseProgramRegistrar owns the registry and secret writes of one install
// hook. A nil repo (no node database) makes it a no-op with a reason: the
// caller logs that, the install stays successful.
type databaseProgramRegistrar struct {
	root   string
	runDir string
	// manifestDir is where the packaged manifests live; finding the app's
	// manifest is what tells the hook the app is a database program at all.
	manifestDir string
	repo        *databaserepo.Repo
	secrets     *databaseSecrets
	log         *slog.Logger
	now         func() time.Time
	verify      databaseDSNVerifier
	// socketWait is the post-install socket window; zero disables the wait, so a
	// test does not sleep for an engine that will never appear.
	socketWait time.Duration
}

// newDatabaseProgramRegistrar wires the hook from the agent's own data root and
// node database. The directories follow the same layout the API uses: app data
// under <root>/data/<id>, engine sockets under the run slot.
func newDatabaseProgramRegistrar(root, manifestDir string, repo *databaserepo.Repo,
	secrets *databaseSecrets, log *slog.Logger) *databaseProgramRegistrar {
	if log == nil {
		log = slog.Default()
	}
	return &databaseProgramRegistrar{
		root: root, manifestDir: manifestDir, runDir: paths.RunDir(),
		repo: repo, secrets: secrets, log: log, now: time.Now,
		verify: verifyDatabaseAdminDSN, socketWait: databaseProgramSocketWait,
	}
}

// ensureManagedRow creates or updates the managed registry row of one program,
// without touching credentials. found reports whether the row already existed.
func (r *databaseProgramRegistrar) ensureManagedRow(ctx context.Context,
	app manifest.Manifest, endpoint databaseProgramEndpoint) (databaserepo.Server, bool, error) {
	engine := databaseProgramEngine(app.ID, app.Name)
	if engine == "" {
		return databaserepo.Server{}, false, errors.New(
			"the app is not a MariaDB or PostgreSQL program")
	}
	if r == nil || r.repo == nil {
		return databaserepo.Server{}, false, errors.New(
			"the database registry is not configured on this node")
	}
	def := databaseProgramServer(app, engine, endpoint)
	existing, err := r.repo.GetServer(ctx, app.ID)
	switch {
	case errors.Is(err, databaserepo.ErrNotFound):
		row, createErr := r.repo.CreateServer(ctx, def)
		if createErr != nil {
			return databaserepo.Server{}, false, fmt.Errorf(
				"register database program %s: %w", app.ID, createErr)
		}
		return row, true, nil
	case err != nil:
		return databaserepo.Server{}, false, fmt.Errorf(
			"read database program %s: %w", app.ID, err)
	}
	return r.reconcileManagedRow(ctx, existing, def)
}

// reconcileManagedRow leaves a row the operator owns alone and otherwise writes
// only a real change. The returned bool is always false: the row pre-existed.
func (r *databaseProgramRegistrar) reconcileManagedRow(ctx context.Context,
	existing, def databaserepo.Server) (databaserepo.Server, bool, error) {
	if existing.ManagementMode != databaserepo.ManagementManaged {
		r.log.Info("database program registration: the server row is not managed, left untouched",
			"server", existing.ID, "mode", existing.ManagementMode)
		return existing, false, nil
	}
	def.SecretRef = existing.SecretRef
	if sameDatabaseProgramServer(existing, def) {
		return existing, false, nil
	}
	row, err := r.repo.UpdateServer(ctx, def)
	if err != nil {
		return databaserepo.Server{}, false, fmt.Errorf(
			"register database program %s: %w", def.ID, err)
	}
	return row, false, nil
}

// sameDatabaseProgramServer reports whether the row already says exactly what
// this install would write. A match skips the update, which is what keeps
// resource_version stable across a reinstall.
func sameDatabaseProgramServer(a, b databaserepo.Server) bool {
	return a.Engine == b.Engine && a.Name == b.Name && a.Listen == b.Listen &&
		a.ManagementMode == b.ManagementMode && a.Version == b.Version &&
		a.SecretRef == b.SecretRef
}

// databaseProgramServer is the row one installed program owns: id = app id,
// managed mode, the engine version from the installed manifest, and the
// socket/port the engine listens on.
func databaseProgramServer(app manifest.Manifest, engine string,
	endpoint databaseProgramEndpoint) databaserepo.Server {
	name := strings.TrimSpace(app.Name)
	if name == "" {
		name = app.ID
	}
	return databaserepo.Server{
		ID: app.ID, Engine: databaserepo.Engine(engine), Name: name,
		Listen:         endpoint.listen(),
		ManagementMode: databaserepo.ManagementManaged,
		Version:        strings.TrimSpace(app.Version),
	}
}

// RegisterInstalledProgram is the hook the appstore executor calls after a
// successful install, upgrade or start. It never changes the engine: it links
// the row and, when the app package or the engine's own local auth makes one
// available, verifies and stores an admin DSN.
func (r *databaseProgramRegistrar) RegisterInstalledProgram(ctx context.Context,
	app manifest.Manifest) error {
	if r == nil {
		return errors.New("the database program registrar is not configured")
	}
	engine := databaserepo.Engine(databaseProgramEngine(app.ID, app.Name))
	if engine == "" {
		return nil
	}
	endpoint := r.programEndpoint(ctx, app, engine, true)
	row, created, err := r.ensureManagedRow(ctx, app, endpoint)
	if err != nil {
		return err
	}
	if row.ManagementMode != databaserepo.ManagementManaged {
		return nil
	}
	ref, err := r.ensureAdminSecret(ctx, app, engine, endpoint, row)
	if err != nil {
		if created {
			r.rollbackRow(row.ID)
		}
		return err
	}
	if ref == "" || ref == row.SecretRef {
		return nil
	}
	return r.attachSecret(ctx, row, ref, created)
}

// attachSecret writes the row's new secret_ref. A failure removes the secret
// file this call wrote and, when the row is this call's own, the row too.
func (r *databaseProgramRegistrar) attachSecret(ctx context.Context,
	row databaserepo.Server, ref string, created bool) error {
	row.SecretRef = ref
	if _, err := r.repo.UpdateServer(ctx, row); err != nil {
		r.discardSecret(row.ID)
		if created {
			r.rollbackRow(row.ID)
		}
		return fmt.Errorf("link the admin credential of %s: %w", row.ID, err)
	}
	return nil
}

// ensureAdminSecret returns the row's secret reference, provisioning one only
// when the row has none and the engine offers a verifiable admin login. No
// credential is a normal outcome, not an error: admin_connection="required"
// tells the card to offer the explicit initialize action.
func (r *databaseProgramRegistrar) ensureAdminSecret(ctx context.Context,
	app manifest.Manifest, engine databaserepo.Engine,
	endpoint databaseProgramEndpoint, row databaserepo.Server) (string, error) {
	if r.secrets == nil {
		r.log.Info("database program registration: no agent data root, the admin connection stays manual",
			"app", app.ID)
		return "", nil
	}
	if strings.TrimSpace(row.SecretRef) != "" && r.secrets.Has(row.ID) {
		return row.SecretRef, nil
	}
	dsn, ok := r.provisionAdminDSN(ctx, app, engine, endpoint)
	if !ok {
		r.log.Info("database program registration: the package offered no verifiable admin connection",
			"app", app.ID, "engine", string(engine))
		return "", nil
	}
	ref, err := r.secrets.Write(row.ID, dsn)
	if err != nil {
		return "", fmt.Errorf("store the admin credential of %s: %w", row.ID, err)
	}
	return ref, nil
}

// rollbackRow removes a row this call created. The app stays installed; the
// card simply has no server to manage until a later run or the explicit action
// links one.
func (r *databaseProgramRegistrar) rollbackRow(id string) {
	if err := r.repo.DeleteServer(context.Background(), id); err != nil {
		r.log.Error("database program registration: roll back the server row failed",
			"server", id, "err", err)
	}
}

// discardSecret removes a secret file this call wrote. A missing file is not an
// error; there was nothing to protect.
func (r *databaseProgramRegistrar) discardSecret(id string) {
	if r.secrets == nil {
		return
	}
	if err := r.secrets.Remove(id); err != nil {
		r.log.Error("database program registration: remove the admin credential failed",
			"server", id, "err", err)
	}
}

// findDatabaseProgramManifest loads the packaged manifest of one app. A missing
// directory is a node without app packages, which is not this hook's error to
// invent: the caller reports the file the install itself used.
func findDatabaseProgramManifest(dir, id string) (manifest.Manifest, error) {
	list, err := manifest.LoadDir(dir)
	if err != nil {
		return manifest.Manifest{}, err
	}
	for _, m := range list {
		if m.ID == id {
			return m, nil
		}
	}
	return manifest.Manifest{}, fmt.Errorf("no manifest for app %s in %s", id, dir)
}

// readDatabaseProgramCredential reads one package-provided credential file. A
// file that is missing, empty, too large or not a regular file is "not
// provided"; the content never enters an error or a log line.
func readDatabaseProgramCredential(path string) (string, bool) {
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() == 0 ||
		info.Size() > databaseProgramCredentialMaxBytes {
		return "", false
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", false
	}
	value := strings.TrimSpace(string(raw))
	if value == "" || strings.ContainsRune(value, '\x00') ||
		strings.ContainsAny(value, "\r\n") {
		return "", false
	}
	return value, true
}

// databaseProgramDataDir is the app's data tree, the same path the card
// reports. It is where a package may drop its admin credential file.
func databaseProgramDataDir(root, id string) string {
	return filepath.Join(root, "data", id)
}
