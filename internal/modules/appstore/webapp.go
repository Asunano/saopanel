package appstore

// Web Apps: the store prepares a PHP application and the site module makes it
// reachable. This file owns the payload, the generated config, the one-time
// basic-auth credential and the rollback. It owns no nginx file and no site
// row: those belong to the site module, reached through webapp.Installer.

import (
	"context"
	"crypto/rand"
	"crypto/sha1"
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"saopanel/internal/appstore/manifest"
	"saopanel/internal/appstore/state"
	"saopanel/internal/jobs/appinstall"
	"saopanel/internal/webapp"
)

type installOptions struct {
	ID     string `json:"id"`
	Domain string `json:"domain"`
	DBHost string `json:"db_host"`
	DBPort int    `json:"db_port"`
}

// installResult is returned once, at install time. AuthPassword is never
// stored and never included in a list response.
type installResult struct {
	AppID        string `json:"id"`
	WebAppURL    string `json:"webapp_url,omitempty"`
	AuthUser     string `json:"auth_user,omitempty"`
	AuthPassword string `json:"auth_password,omitempty"`
}

var (
	dbHostPattern = regexp.MustCompile(`^[A-Za-z0-9_.:\[\]-]+$`)
)

func (m *Module) installWebApp(ctx context.Context, mf manifest.Manifest, in installOptions) (installResult, error) {
	plan, err := m.webAppPlan(ctx, mf, in)
	if err != nil {
		return installResult{}, err
	}
	domain, dbHost, dbPort, root := plan.domain, plan.dbHost, plan.dbPort, plan.root
	rec := state.Record{ID: mf.ID, Version: mf.Version, Build: mf.Build,
		VersionDir: mf.Dir(), State: state.Installing, Unit: "", Capabilities: mf.Capabilities}
	if err := m.deps.State.Put(ctx, rec); err != nil {
		return installResult{}, err
	}
	fail := func(err error) (installResult, error) {
		if m.deps.Installer != nil {
			_ = m.deps.Installer.RemovePayload(ctx, mf)
		}
		_ = m.deps.State.Delete(ctx, mf.ID)
		return installResult{}, err
	}

	payload, err := m.deps.Installer.InstallPayload(ctx, mf, nil)
	if err != nil {
		return fail(err)
	}
	user, password, err := writeAuth(m.deps.DataDir, mf.ID)
	if err != nil {
		return fail(appinstall.Coded(appinstall.CodeManifest, "write basic-auth credential", err))
	}
	if err := renderWebAppConfig(m.deps.DataDir, mf, payload, dbHost, dbPort); err != nil {
		m.cleanupWebAppFiles(mf)
		return fail(appinstall.Coded(appinstall.CodeManifest, "render config.inc.php", err))
	}
	res, err := m.deps.WebApps.EnsureWebApp(ctx, webapp.Spec{
		ID: mf.ID, Name: mf.Name, Domains: []string{domain}, Root: root,
		PHPVersion: mf.Web.PHPVersion, PayloadDir: payload,
		AuthFile:     webapp.AuthPath(m.deps.DataDir, mf.ID),
		DatabaseHost: dbHost, DatabasePort: dbPort,
	})
	if err != nil {
		m.cleanupWebAppFiles(mf)
		return fail(err)
	}
	st := webapp.State{
		ID: mf.ID, Version: mf.Version, Build: mf.Build, Domain: domain,
		URL: res.URL, Root: root, AuthUser: user, DatabaseHost: dbHost,
		DatabasePort: dbPort, InstalledAt: time.Now().UTC(),
	}
	if err := webapp.Write(m.deps.DataDir, st); err != nil {
		_ = m.deps.WebApps.RemoveWebApp(ctx, mf.ID)
		m.cleanupWebAppFiles(mf)
		return fail(appinstall.Coded("webapp_state_failed", "record the Web App state", err))
	}
	if err := m.deps.State.SetState(ctx, mf.ID, state.Running, ""); err != nil {
		return installResult{AppID: mf.ID}, err
	}
	m.deps.Logger.Info("appstore.webapp.installed", "app", mf.ID, "domain", domain, "url", res.URL)
	return installResult{AppID: mf.ID, WebAppURL: res.URL, AuthUser: user, AuthPassword: password}, nil
}

type webAppPlan struct {
	domain string
	dbHost string
	dbPort int
	root   string
}

func (m *Module) webAppPlan(ctx context.Context, mf manifest.Manifest, in installOptions) (webAppPlan, error) {
	if m.deps.Installer == nil || m.deps.WebApps == nil || m.deps.DataDir == "" {
		return webAppPlan{}, appinstall.Coded("executor_unavailable",
			"this panel has no Web App installer", nil)
	}
	domain, err := webAppDomain(in.Domain)
	if err != nil {
		return webAppPlan{}, err
	}
	if rec, ok := m.stateOf(ctx, mf.ID); ok && rec.State != state.NotInstalled {
		if rec.State == state.Installing || rec.State == state.Stopped {
			// A crashed attempt left a row but no state file. The state file is
			// the durable proof that a site exists; without it this is a retry.
			_ = m.deps.State.Delete(ctx, mf.ID)
		} else {
			return webAppPlan{}, appinstall.Coded(appinstall.CodeBusy,
				"the Web App is already installed or changing", nil)
		}
	}
	if _, err := webapp.Read(m.deps.DataDir, mf.ID); err == nil {
		return webAppPlan{}, appinstall.Coded(appinstall.CodeBusy,
			"the Web App state already exists; remove it first", nil)
	}
	dbHost, dbPort, err := databaseEndpoint(in.DBHost, in.DBPort)
	if err != nil {
		return webAppPlan{}, err
	}
	root := mf.Web.Root
	if root == "" {
		root = "/www/" + mf.ID
	}
	return webAppPlan{domain: domain, dbHost: dbHost, dbPort: dbPort, root: root}, nil
}

func (m *Module) uninstallWebApp(ctx context.Context, mf manifest.Manifest) error {
	if m.deps.WebApps == nil {
		return appinstall.Coded("executor_unavailable", "this panel has no Web App installer", nil)
	}
	if err := m.deps.State.SetState(ctx, mf.ID, state.Removing, ""); err != nil {
		return err
	}
	if err := m.deps.WebApps.RemoveWebApp(ctx, mf.ID); err != nil {
		_ = m.deps.State.SetState(ctx, mf.ID, state.Stopped, err.Error())
		return err
	}
	if m.deps.Installer != nil {
		if err := m.deps.Installer.RemovePayload(ctx, mf); err != nil {
			_ = m.deps.State.SetState(ctx, mf.ID, state.Stopped, err.Error())
			return err
		}
	}
	if err := webapp.RemoveState(m.deps.DataDir, mf.ID); err != nil {
		_ = m.deps.State.SetState(ctx, mf.ID, state.Stopped, err.Error())
		return err
	}
	m.cleanupWebAppFiles(mf)
	if err := m.deps.State.Delete(ctx, mf.ID); err != nil {
		return err
	}
	m.deps.Logger.Info("appstore.webapp.removed", "app", mf.ID)
	return nil
}

// WebAppURL is the database module's lookup: it sees a URL only when the Web
// App is installed and recorded.
func (m *Module) WebAppURL(_ context.Context, id string) (string, bool) {
	if m.deps.DataDir == "" {
		return "", false
	}
	st, err := webapp.Read(m.deps.DataDir, id)
	if err != nil || st.URL == "" {
		return "", false
	}
	return st.URL, true
}

// cleanupWebAppFiles removes credentials and generated config. It is used on
// a failed install and after a successful uninstall. The web root is not here:
// a Web App uninstall keeps /www.
func (m *Module) cleanupWebAppFiles(mf manifest.Manifest) {
	for _, p := range []string{
		webapp.AuthPath(m.deps.DataDir, mf.ID),
		webapp.SecretPath(m.deps.DataDir, mf.ID),
		webapp.StatePath(m.deps.DataDir, mf.ID),
	} {
		if err := webapp.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
			m.deps.Logger.Warn("appstore.webapp.cleanup", "path", p, "err", err)
		}
	}
	_ = os.RemoveAll(webapp.TempPath(m.deps.DataDir, mf.ID))
}

func webAppDomain(raw string) (string, error) {
	d := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(raw)), ".")
	if d == "" {
		return "", appinstall.Coded("args_invalid", "domain is required for a Web App", nil)
	}
	if net.ParseIP(d) != nil {
		return "", appinstall.Coded("tls_domain_required",
			"a Web App needs a DNS name; ACME does not issue for an IP address", nil)
	}
	if len(d) > 253 || strings.ContainsAny(d, " /\\") {
		return "", appinstall.Coded("args_invalid", "domain is not a hostname", nil)
	}
	return d, nil
}

func databaseEndpoint(host string, port int) (string, int, error) {
	host = strings.TrimSpace(host)
	if host == "" {
		host = "127.0.0.1"
	}
	if !dbHostPattern.MatchString(host) {
		return "", 0, appinstall.Coded("args_invalid", "database host is not a hostname or address", nil)
	}
	if port == 0 {
		port = 3306
	}
	if port < 1 || port > 65535 {
		return "", 0, appinstall.Coded("args_invalid", "database port is not a port", nil)
	}
	return host, port, nil
}

// writeAuth creates the htpasswd file. The password is returned to the caller
// once and never written anywhere else.
func writeAuth(dataDir, id string) (string, string, error) {
	suffix, err := randText(6)
	if err != nil {
		return "", "", err
	}
	user := "pma_" + suffix
	password, err := randText(24)
	if err != nil {
		return "", "", err
	}
	sum := sha1.Sum([]byte(password))
	line := user + ":{SHA}" + base64.StdEncoding.EncodeToString(sum[:]) + "\n"
	dir := webapp.Dir(dataDir, id)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", "", err
	}
	if err := writeFile0600(webapp.AuthPath(dataDir, id), []byte(line)); err != nil {
		return "", "", err
	}
	return user, password, nil
}

// renderWebAppConfig writes config.inc.php and the blowfish secret. There is
// no database user, password or DSN in either file.
func renderWebAppConfig(dataDir string, mf manifest.Manifest, payload, dbHost string, dbPort int) error {
	secretPath := webapp.SecretPath(dataDir, mf.ID)
	secret, err := randText(32)
	if err != nil {
		return err
	}
	if err := writeFile0600(secretPath, []byte(secret+"\n")); err != nil {
		return err
	}
	if err := os.MkdirAll(webapp.TempPath(dataDir, mf.ID), 0o700); err != nil {
		return err
	}
	body := fmt.Sprintf(`<?php
declare(strict_types=1);

$cfg['blowfish_secret'] = '%s';
$cfg['VersionCheck'] = false;
$cfg['ShowPhpInfo'] = false;
$cfg['AllowArbitraryServer'] = false;
$cfg['TempDir'] = '%s';

$i = 0;
$i++;
$cfg['Servers'][$i]['auth_type'] = 'cookie';
$cfg['Servers'][$i]['host'] = '%s';
$cfg['Servers'][$i]['port'] = '%s';
$cfg['Servers'][$i]['compress'] = false;
$cfg['Servers'][$i]['AllowNoPassword'] = false;
$cfg['Servers'][$i]['hide_db'] = '^(information_schema|performance_schema|mysql|sys)$';
`, secret, shellQuotePHP(webapp.TempPath(dataDir, mf.ID)), dbHost, strconv.Itoa(dbPort))
	return writeFile0600(filepath.Join(payload, "config.inc.php"), []byte(body))
}

// shellQuotePHP keeps a path from ending the single-quoted PHP string. Paths
// are generated, but this is the one string in the file that is not a fixed
// literal.
func shellQuotePHP(s string) string {
	return strings.ReplaceAll(strings.ReplaceAll(s, `\`, `\\`), `'`, `\'`)
}

func writeFile0600(path string, body []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".saopanel-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer webapp.Remove(name)
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(body); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(name, path)
}

func randText(n int) (string, error) {
	raw := make([]byte, n)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	return strings.TrimRight(base64.RawURLEncoding.EncodeToString(raw), "="), nil
}
