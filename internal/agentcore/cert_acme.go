package agentcore

// The ACME half of the certificate surface. lego does the protocol; this
// file supplies the account key, the HTTP-01 challenge writer and the
// directory URL. The certificate bytes are returned to cert.go, which owns
// the nginx test and the rollback.

import (
	"context"
	"crypto"
	"crypto/x509"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/go-acme/lego/v4/certcrypto"
	"github.com/go-acme/lego/v4/certificate"
	"github.com/go-acme/lego/v4/lego"
	"github.com/go-acme/lego/v4/registration"
)

// acmeUser is lego's view of the panel's account. The registration resource
// is not persisted: lego registers the same key again, and the ACME server
// answers with the existing account URL.
type acmeUser struct {
	email string
	key   crypto.Signer
	reg   *registration.Resource
}

func (u *acmeUser) GetEmail() string                        { return u.email }
func (u *acmeUser) GetRegistration() *registration.Resource { return u.reg }
func (u *acmeUser) GetPrivateKey() crypto.PrivateKey        { return u.key }

// http01Writer writes the token where nginx already serves
// /.well-known/acme-challenge/ from. It does not start a server: the site's
// HTTP block is the server.
type http01Writer struct {
	root string
}

func (w *http01Writer) Present(domain, token, keyAuth string) error {
	if token == "" || strings.ContainsAny(token, `/\`) {
		return fmt.Errorf("acme: invalid challenge token")
	}
	dir := filepath.Join(w.root, ".well-known", "acme-challenge")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	return writeAtomic(filepath.Join(dir, token), []byte(keyAuth), 0o644)
}

func (w *http01Writer) CleanUp(domain, token, keyAuth string) error {
	if token == "" || strings.ContainsAny(token, `/\`) {
		return nil
	}
	err := os.Remove(filepath.Join(w.root, ".well-known", "acme-challenge", token))
	if os.IsNotExist(err) {
		return nil
	}
	return err
}

// obtainCertificate runs one ACME order. It returns lego's PEM bytes; nothing
// is written to the certificate directory until the order succeeded.
func (m *SiteManager) obtainCertificate(ctx context.Context, req SiteCertRequest) (*certificate.Resource, error) {
	user, err := m.acmeUser(req.Email)
	if err != nil {
		return nil, err
	}
	cfg := lego.NewConfig(user)
	cfg.UserAgent = "saopanel-agent"
	if req.Directory != "" {
		cfg.CADirURL = req.Directory
	}
	cfg.Certificate.KeyType = certcrypto.EC256
	client, err := lego.NewClient(cfg)
	if err != nil {
		return nil, err
	}
	if err := client.Challenge.SetHTTP01Provider(&http01Writer{root: m.opts.AcmeRoot}); err != nil {
		return nil, err
	}
	if _, err := client.Registration.Register(registration.RegisterOptions{
		TermsOfServiceAgreed: true,
	}); err != nil {
		return nil, fmt.Errorf("register ACME account: %w", err)
	}
	// The context is carried by the HTTP client through lego's config only
	// indirectly; the agent call is bounded by the transport timeout.
	_ = ctx
	var res *certificate.Resource
	if certificateHasIP(req.Domains) {
		res, err = obtainIPCertificate(client, req)
	} else {
		res, err = client.Certificate.Obtain(certificate.ObtainRequest{
			Domains: req.Domains,
			Bundle:  true,
			Profile: req.Profile,
		})
	}
	if err != nil {
		return nil, err
	}
	if err := m.saveACMEAccountSettings(req.Email, req.Directory); err != nil {
		return nil, fmt.Errorf("remember ACME account settings: %w", err)
	}
	return res, nil
}

// obtainIPCertificate builds the CSR explicitly because lego's Obtain puts the
// first identifier in the CommonName, and Let's Encrypt rejects an IP literal
// in CommonName (badCSR). The ACME identifier order still comes from the CSR's
// SAN list, so DNS SANs and IP SANs are both carried, with an empty subject.
func obtainIPCertificate(client *lego.Client, req SiteCertRequest) (*certificate.Resource, error) {
	csr, key, err := newIPCertificateCSR(req.Domains)
	if err != nil {
		return nil, err
	}
	return client.Certificate.ObtainForCSR(certificate.ObtainForCSRRequest{
		CSR: csr, PrivateKey: key, Bundle: true, Profile: req.Profile,
	})
}

func newIPCertificateCSR(domains []string) (*x509.CertificateRequest, crypto.PrivateKey, error) {
	key, err := certcrypto.GeneratePrivateKey(certcrypto.EC256)
	if err != nil {
		return nil, nil, fmt.Errorf("generate certificate key: %w", err)
	}
	raw, err := certcrypto.CreateCSR(key, certcrypto.CSROptions{Domain: "", SAN: domains})
	if err != nil {
		return nil, nil, fmt.Errorf("create certificate CSR: %w", err)
	}
	csr, err := x509.ParseCertificateRequest(raw)
	if err != nil {
		return nil, nil, fmt.Errorf("parse certificate CSR: %w", err)
	}
	return csr, key, nil
}

// acmeUser loads or creates the account key. A new key on every issue would
// create a new ACME account each time, which is exactly the kind of quiet
// rate-limit bug an account key file prevents.
func (m *SiteManager) acmeUser(email string) (*acmeUser, error) {
	if err := os.MkdirAll(m.opts.AcmeRoot, 0o755); err != nil {
		return nil, fmt.Errorf("create acme root: %w", err)
	}
	path := filepath.Join(m.opts.AcmeRoot, "account.key")
	raw, err := os.ReadFile(path)
	if err == nil {
		key, err := certcrypto.ParsePEMPrivateKey(raw)
		if err != nil {
			return nil, fmt.Errorf("read account key: %w", err)
		}
		signer, ok := key.(crypto.Signer)
		if !ok {
			return nil, fmt.Errorf("account key is not a signer")
		}
		return &acmeUser{email: email, key: signer}, nil
	}
	if !os.IsNotExist(err) {
		return nil, fmt.Errorf("read account key: %w", err)
	}
	key, err := certcrypto.GeneratePrivateKey(certcrypto.RSA2048)
	if err != nil {
		return nil, fmt.Errorf("generate account key: %w", err)
	}
	signer, ok := key.(crypto.Signer)
	if !ok {
		return nil, fmt.Errorf("generated account key is not a signer")
	}
	if err := writeAtomic(path, certcrypto.PEMEncode(key), 0o600); err != nil {
		return nil, fmt.Errorf("write account key: %w", err)
	}
	return &acmeUser{email: email, key: signer}, nil
}
