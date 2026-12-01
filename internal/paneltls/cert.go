package paneltls

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"fmt"
	"io/fs"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"
)

const selfSignedWarning = "using a self-signed certificate; browsers will show a trust warning"

type material struct {
	cert       tls.Certificate
	source     string
	certFile   string
	warning    string
	selfSigned bool
}

func certificateFor(opts Options) (material, error) {
	if opts.CertFile != "" || opts.KeyFile != "" {
		if opts.CertFile == "" || opts.KeyFile == "" {
			return material{}, errors.New("panel TLS certificate pair is incomplete")
		}
		cert, err := loadKeyPair(opts.CertFile, opts.KeyFile)
		return material{
			cert:     cert,
			source:   SourceExternal,
			certFile: opts.CertFile,
		}, err
	}
	if !opts.SelfSigned {
		return material{}, errors.New("panel_tls: cert_file/key_file are empty and self_signed is false")
	}
	return loadOrGenerate(opts)
}

func loadKeyPair(certFile, keyFile string) (tls.Certificate, error) {
	if err := checkRegularFile(certFile, "certificate"); err != nil {
		return tls.Certificate{}, err
	}
	if err := checkPrivateKey(keyFile); err != nil {
		return tls.Certificate{}, err
	}
	certPEM, err := os.ReadFile(certFile)
	if err != nil {
		return tls.Certificate{}, fmt.Errorf("read certificate: %w", err)
	}
	keyPEM, err := os.ReadFile(keyFile)
	if err != nil {
		return tls.Certificate{}, fmt.Errorf("read private key: %w", err)
	}
	cert, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		return tls.Certificate{}, fmt.Errorf("load certificate pair: %w", err)
	}
	return cert, nil
}

func checkRegularFile(path, label string) error {
	info, err := os.Stat(path)
	if err != nil {
		return fmt.Errorf("stat %s: %w", label, err)
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("%s is not a regular file", label)
	}
	return nil
}

func checkPrivateKey(path string) error {
	info, err := os.Stat(path)
	if err != nil {
		return fmt.Errorf("stat private key: %w", err)
	}
	if !info.Mode().IsRegular() {
		return errors.New("private key is not a regular file")
	}
	if runtime.GOOS == "windows" {
		return nil
	}
	perm := info.Mode().Perm()
	if perm&0o400 == 0 {
		return errors.New("private key is not owner-readable")
	}
	if perm&0o020 != 0 {
		return errors.New("private key is group-writable")
	}
	if perm&0o007 != 0 {
		return errors.New("private key is accessible by other users")
	}
	return nil
}

func loadOrGenerate(opts Options) (material, error) {
	if strings.TrimSpace(opts.CertDir) == "" {
		return material{}, errors.New("panel_tls: certificate directory is empty")
	}
	certPath := filepath.Join(opts.CertDir, CertFileName)
	keyPath := filepath.Join(opts.CertDir, KeyFileName)

	certExists, err := pathExists(certPath)
	if err != nil {
		return material{}, err
	}
	keyExists, err := pathExists(keyPath)
	if err != nil {
		return material{}, err
	}
	if certExists && keyExists {
		cert, err := loadKeyPair(certPath, keyPath)
		return material{
			cert:       cert,
			source:     SourceSelfSigned,
			certFile:   certPath,
			warning:    selfSignedWarning,
			selfSigned: true,
		}, err
	}
	if certExists || keyExists {
		return material{}, errors.New("panel TLS generated certificate pair is incomplete; remove both files and retry")
	}
	if err := os.MkdirAll(opts.CertDir, 0o700); err != nil {
		return material{}, fmt.Errorf("create certificate directory: %w", err)
	}
	certPEM, keyPEM, err := makeSelfSigned(opts)
	if err != nil {
		return material{}, err
	}
	if err := writeNewFile(certPath, certPEM, 0o644); err != nil {
		return material{}, fmt.Errorf("write certificate: %w", err)
	}
	if err := writeNewFile(keyPath, keyPEM, 0o600); err != nil {
		_ = os.Remove(certPath)
		return material{}, fmt.Errorf("write private key: %w", err)
	}
	cert, err := loadKeyPair(certPath, keyPath)
	if err != nil {
		return material{}, err
	}
	return material{
		cert:       cert,
		source:     SourceSelfSigned,
		certFile:   certPath,
		warning:    selfSignedWarning,
		selfSigned: true,
	}, nil
}

func pathExists(path string) (bool, error) {
	_, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	return err == nil, err
}

func writeNewFile(path string, data []byte, perm fs.FileMode) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, perm)
	if err != nil {
		return err
	}
	if err := f.Chmod(perm); err != nil {
		f.Close()
		return err
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

func makeSelfSigned(opts Options) ([]byte, []byte, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, nil, fmt.Errorf("generate TLS key: %w", err)
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		return nil, nil, fmt.Errorf("generate certificate serial: %w", err)
	}
	if serial.Sign() == 0 {
		serial.SetInt64(1)
	}

	now := time.Now()
	tmpl := &x509.Certificate{
		SerialNumber:          serial,
		Subject:               pkix.Name{CommonName: "SAO Panel"},
		NotBefore:             now.Add(-5 * time.Minute),
		NotAfter:              now.Add(SelfSignedValidity),
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
		IsCA:                  false,
	}
	for _, host := range certificateHosts(opts.Listen, opts.Hostname) {
		if ip := net.ParseIP(host); ip != nil {
			tmpl.IPAddresses = append(tmpl.IPAddresses, ip)
			continue
		}
		tmpl.DNSNames = append(tmpl.DNSNames, host)
	}

	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		return nil, nil, fmt.Errorf("create self-signed certificate: %w", err)
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return nil, nil, fmt.Errorf("marshal TLS key: %w", err)
	}
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER})
	return certPEM, keyPEM, nil
}

func certificateHosts(listen, configuredHostname string) []string {
	seen := map[string]struct{}{}
	add := func(host string) {
		host = strings.TrimSpace(host)
		if host == "" || host == "0.0.0.0" || host == "::" {
			return
		}
		seen[host] = struct{}{}
	}

	if host, _, err := net.SplitHostPort(listen); err == nil {
		add(host)
	} else {
		add(listen)
	}
	add(configuredHostname)
	if name, err := os.Hostname(); err == nil {
		add(name)
	}
	add("localhost")
	add("127.0.0.1")
	add("::1")
	for _, addr := range localAddresses() {
		add(addr)
	}

	out := make([]string, 0, len(seen))
	for host := range seen {
		out = append(out, host)
	}
	sort.Strings(out)
	return out
}

func localAddresses() []string {
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return nil
	}
	out := make([]string, 0, len(addrs))
	for _, addr := range addrs {
		raw := strings.SplitN(addr.String(), "/", 2)[0]
		if ip := net.ParseIP(raw); ip != nil {
			out = append(out, ip.String())
		}
	}
	return out
}
