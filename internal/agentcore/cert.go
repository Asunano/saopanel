package agentcore

// Certificate installation on the node. The ACME protocol lives in
// cert_acme.go; this file owns the local contract: validate the request,
// write the certificate and key with the right modes, prove the configuration
// with nginx -t, then reload. A failed replacement puts the old files back and
// leaves nginx serving them.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/go-acme/lego/v4/certcrypto"
)

const (
	codeCertDomainRequired = "tls_domain_required"
	codeACMEEmailRequired  = "acme_email_required"
	codeACMEFailed         = "acme_failed"
	codeCertWriteFailed    = "cert_write_failed"
)

var (
	certDomainPattern = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?(\.[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?)*$`)
	certNumericDots   = regexp.MustCompile(`^\d+(?:\.\d+)+$`)
)

// IssueCertificate obtains a certificate and installs it, or renews the
// certificate at the same paths. The caller decides whether the site row is
// updated; this method never touches a site configuration file.
func (m *SiteManager) IssueCertificate(ctx context.Context, req SiteCertRequest) SiteCertResult {
	req, err := validateCertRequest(req)
	if err != nil {
		return SiteCertResult{Code: errorCode(err), Msg: err.Error()}
	}
	m.fileMu.Lock()
	defer m.fileMu.Unlock()

	res, err := m.obtainCertificate(ctx, req)
	if err != nil {
		return SiteCertResult{Code: codeACMEFailed, Msg: err.Error()}
	}
	return m.installCertificate(ctx, req, res.Certificate, res.PrivateKey)
}

// validateCertRequest normalises and checks the public inputs. DNS names and
// IPv4/IPv6 literals are both ACME identifiers now. A certificate containing an
// IP uses Let's Encrypt's "shortlived" profile (about 160 hours), whose short
// lifetime is why the agent renews it automatically before expiry.
func validateCertRequest(req SiteCertRequest) (SiteCertRequest, error) {
	req.SiteID = strings.TrimSpace(strings.ToLower(req.SiteID))
	req.Email = strings.TrimSpace(req.Email)
	req.Directory = strings.TrimSpace(req.Directory)
	if !validSiteID(req.SiteID) {
		return req, &codedError{"args_invalid", "bad site id"}
	}
	if req.Email == "" {
		return req, &codedError{codeACMEEmailRequired, "security.acme.email is required before issuing a certificate"}
	}
	if !strings.Contains(req.Email, "@") {
		return req, &codedError{"args_invalid", "the ACME email is not an email address"}
	}
	if req.Directory != "" {
		u, err := url.Parse(req.Directory)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return req, &codedError{"args_invalid", "the ACME directory is not an HTTP(S) URL"}
		}
	}
	if len(req.Domains) == 0 {
		return req, &codedError{codeCertDomainRequired, "a certificate needs at least one domain"}
	}
	if len(req.Domains) > 16 {
		return req, &codedError{"args_invalid", "at most 16 domains per certificate"}
	}
	seen := map[string]bool{}
	out := make([]string, 0, len(req.Domains))
	hasIP := false
	for _, raw := range req.Domains {
		d, isIP, err := normalizeCertDomain(raw)
		if err != nil {
			return req, err
		}
		if isIP {
			hasIP = true
		}
		if seen[d] {
			continue
		}
		seen[d] = true
		out = append(out, d)
	}
	req.Domains = out
	if hasIP {
		req.Profile = "shortlived"
	} else {
		req.Profile = ""
	}
	return req, nil
}

// normalizeCertDomain accepts a DNS name or an IPv4/IPv6 literal and returns
// its canonical lowercase form plus whether it is an IP identifier.
func normalizeCertDomain(raw string) (string, bool, error) {
	d := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(raw)), ".")
	if d == "" {
		return "", false, &codedError{"args_invalid", "a certificate domain is empty"}
	}
	if ip := net.ParseIP(d); ip != nil {
		if v4 := ip.To4(); v4 != nil {
			return v4.String(), true, nil
		}
		return ip.String(), true, nil
	}
	if certNumericDots.MatchString(d) {
		return "", false, &codedError{"args_invalid", fmt.Sprintf("%q is not a valid IP address", d)}
	}
	if len(d) > 253 || !certDomainPattern.MatchString(d) {
		return "", false, &codedError{"args_invalid", fmt.Sprintf("%q is not a hostname or IP address", d)}
	}
	return d, false, nil
}

func errorCode(err error) string {
	var coded interface{ Code() string }
	if errors.As(err, &coded) {
		return coded.Code()
	}
	return "args_invalid"
}

// installCertificate writes the files, tests nginx and reloads. The previous
// files are the rollback: a failed test or reload restores them and tests
// again, so the old certificate keeps serving.
func (m *SiteManager) installCertificate(ctx context.Context, req SiteCertRequest, certPEM, keyPEM []byte) SiteCertResult {
	primary := req.Domains[0]
	dir := filepath.Join(m.opts.CertDir, primary)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return SiteCertResult{Code: codeCertWriteFailed, Msg: "create cert dir: " + err.Error()}
	}
	certPath := filepath.Join(dir, "fullchain.pem")
	keyPath := filepath.Join(dir, "privkey.pem")
	oldCert, certExisted, err := readOptional(certPath)
	if err != nil {
		return SiteCertResult{Code: codeCertWriteFailed, Msg: err.Error()}
	}
	oldKey, keyExisted, err := readOptional(keyPath)
	if err != nil {
		return SiteCertResult{Code: codeCertWriteFailed, Msg: err.Error()}
	}
	if err := writeAtomic(keyPath, keyPEM, 0o600); err != nil {
		return SiteCertResult{Code: codeCertWriteFailed, Msg: "write private key: " + err.Error()}
	}
	if err := writeAtomic(certPath, certPEM, 0o644); err != nil {
		m.restoreCertFiles(certPath, keyPath, oldCert, oldKey, certExisted, keyExisted)
		return SiteCertResult{Code: codeCertWriteFailed, Msg: "write certificate: " + err.Error()}
	}
	m.ownCertFiles(certPath, keyPath)

	if err := m.testAndReload(ctx); err != nil {
		m.restoreCertFiles(certPath, keyPath, oldCert, oldKey, certExisted, keyExisted)
		_ = m.testAndReload(ctx)
		return SiteCertResult{Code: errorCode(err), Msg: err.Error()}
	}

	meta, err := certificateMetadata(certPEM)
	if err != nil {
		// The files are installed and nginx accepted them. Returning an error
		// here would make the panel think the issue failed; keep the paths and
		// report the metadata problem instead.
		return SiteCertResult{OK: true, PrimaryDomain: primary, Domains: req.Domains,
			CertPath: certPath, KeyPath: keyPath, Msg: "certificate metadata: " + err.Error()}
	}
	meta.OK = true
	meta.PrimaryDomain = primary
	meta.Domains = req.Domains
	meta.CertPath = certPath
	meta.KeyPath = keyPath
	return meta
}

func (m *SiteManager) testAndReload(ctx context.Context) error {
	t, err := m.nginx()
	if err != nil {
		return &codedError{"nginx_missing", err.Error()}
	}
	if _, err := m.runTest(ctx, maxNginxOutput, t, "-t"); err != nil {
		return &codedError{"nginx_test_failed", err.Error()}
	}
	if _, err := m.runCapped(ctx, t, "-s", "reload"); err != nil {
		return &codedError{"nginx_reload_failed", err.Error()}
	}
	return nil
}

// Reload is the no-config-change refresh used after a renewal. It is
// deliberately separate from site.apply: a renewal must not allocate a new
// configuration version.
func (m *SiteManager) Reload(ctx context.Context) SiteReloadResult {
	m.fileMu.Lock()
	defer m.fileMu.Unlock()
	t, err := m.nginx()
	if err != nil {
		return SiteReloadResult{Code: "nginx_missing", Msg: err.Error()}
	}
	out, err := m.runTest(ctx, maxNginxOutput, t, "-t")
	if err != nil {
		return SiteReloadResult{Code: "nginx_test_failed", Msg: err.Error(), Output: out}
	}
	out2, err := m.runCapped(ctx, t, "-s", "reload")
	if err != nil {
		return SiteReloadResult{Code: "nginx_reload_failed", Msg: err.Error(), Output: out + out2}
	}
	return SiteReloadResult{OK: true, Output: out}
}

func readOptional(path string) ([]byte, bool, error) {
	b, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	return b, true, nil
}

func (m *SiteManager) restoreCertFiles(certPath, keyPath string, cert, key []byte, certExisted, keyExisted bool) {
	if certExisted {
		if err := writeAtomic(certPath, cert, 0o644); err != nil {
			m.log.Error("site.cert.restore", "path", certPath, "err", err)
		}
	} else if err := os.Remove(certPath); err != nil && !os.IsNotExist(err) {
		m.log.Error("site.cert.restore.remove", "path", certPath, "err", err)
	}
	if keyExisted {
		if err := writeAtomic(keyPath, key, 0o600); err != nil {
			m.log.Error("site.cert.restore", "path", keyPath, "err", err)
		}
	} else if err := os.Remove(keyPath); err != nil && !os.IsNotExist(err) {
		m.log.Error("site.cert.restore.remove", "path", keyPath, "err", err)
	}
	m.ownCertFiles(certPath, keyPath)
}

// ownCertFiles gives the serving account read access to the certificate and
// the private key. The key stays mode 0600; it is the owner that changes.
func (m *SiteManager) ownCertFiles(paths ...string) {
	u, err := m.lookupUser(m.opts.ServiceUser)
	if err != nil || u.Uid == "0" {
		return
	}
	uid, err := strconv.Atoi(u.Uid)
	if err != nil {
		return
	}
	gid, err := strconv.Atoi(u.Gid)
	if err != nil {
		return
	}
	for _, path := range paths {
		if err := os.Chown(path, uid, gid); err != nil {
			m.log.Warn("site.cert.chown", "path", path, "err", err)
		}
	}
}

func certificateMetadata(certPEM []byte) (SiteCertResult, error) {
	certs, err := certcrypto.ParsePEMBundle(certPEM)
	if err != nil {
		return SiteCertResult{}, err
	}
	leaf := certs[0]
	sum := sha256.Sum256(leaf.Raw)
	return SiteCertResult{
		NotBefore:         leaf.NotBefore.UTC(),
		NotAfter:          leaf.NotAfter.UTC(),
		Serial:            leaf.SerialNumber.Text(16),
		FingerprintSHA256: hex.EncodeToString(sum[:]),
	}, nil
}
