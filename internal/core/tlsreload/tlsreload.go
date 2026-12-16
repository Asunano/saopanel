// Package tlsreload loads one cert/key/CA triple as a unit and notices when a
// file on disk is replaced.
//
// P8-5 mTLS serves a certificate for the life of the process, so rotating a
// file used to require a restart. A Reloader keeps the parsed material and the
// (mtime, size) of the three files it came from: a later Get reads only the
// stats and reloads when any of them moved. The three files are always parsed
// together, so a half-written rotation (new cert, old key) fails as a whole and
// the caller never serves a mismatched pair.
//
// The previous material is never discarded on a failed reload: Get returns it
// together with the error and leaves the recorded signature alone, so the next
// call tries again. Whether to keep serving the previous identity or fail the
// handshake is the caller's policy, not this package's.
package tlsreload

import (
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"os"
	"sync"
	"time"
)

// Files names the three PEM files one TLS identity is built from.
type Files struct {
	CertFile string
	KeyFile  string
	CAFile   string
	// CertName, KeyName and CAName are the configuration keys used in error
	// messages, so a failed load names the same field the operator set. Empty
	// falls back to "cert", "key" and "ca".
	CertName string
	KeyName  string
	CAName   string
}

// names returns the three operator-facing labels, with defaults.
func (f Files) names() (string, string, string) {
	cert, key, ca := f.CertName, f.KeyName, f.CAName
	if cert == "" {
		cert = "cert"
	}
	if key == "" {
		key = "key"
	}
	if ca == "" {
		ca = "ca"
	}
	return cert, key, ca
}

// Material is one parsed identity: the keypair and the CA pool from the same
// read. A server uses Pool for ClientCAs, a client for RootCAs.
type Material struct {
	Cert tls.Certificate
	Pool *x509.CertPool
}

// fileID is what "the file changed" means without reading it: the same size and
// mtime as the last successful load means the content is assumed unchanged.
type fileID struct {
	modTime time.Time
	size    int64
}

// Reloader owns the current material and the signature it was loaded from. It
// is safe for concurrent use; a caller may share one across handshakes.
type Reloader struct {
	files Files

	mu     sync.Mutex
	cur    *Material
	loaded bool
	id     [3]fileID
}

// New returns a Reloader that has not read anything yet: the first Get loads.
func New(f Files) *Reloader { return &Reloader{files: f} }

// Get returns material for the files' current version. When no file moved since
// the last successful load it returns the cached material without reading the
// files again. force re-reads regardless, which is what SIGHUP uses: a file
// restored to the same size and mtime still gets picked up.
//
// A failed reload returns the previous material (nil on the first load) and the
// error; the failed version is not recorded, so a later Get retries it.
func (r *Reloader) Get(force bool) (*Material, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	ids, err := statFiles(r.files)
	if err != nil {
		return r.cur, err
	}
	if !force && r.loaded && r.id == ids {
		return r.cur, nil
	}
	mat, err := load(r.files)
	if err != nil {
		return r.cur, err
	}
	r.cur, r.id, r.loaded = mat, ids, true
	return mat, nil
}

// statFiles records the signature of all three files. It stats before reading:
// a replacement that lands during the read leaves the old signature recorded,
// so the next Get sees the difference and reloads again. A stat failure is a
// failed rotation, not a reason to keep a signature that hides it.
func statFiles(f Files) ([3]fileID, error) {
	certName, keyName, caName := f.names()
	paths := [3]string{f.CertFile, f.KeyFile, f.CAFile}
	names := [3]string{certName, keyName, caName}
	var ids [3]fileID
	for i, p := range paths {
		fi, err := os.Stat(p)
		if err != nil {
			return ids, fmt.Errorf("tls reload: %s %s: %w", names[i], p, err)
		}
		if !fi.Mode().IsRegular() {
			return ids, fmt.Errorf("tls reload: %s %s is not a regular file", names[i], p)
		}
		ids[i] = fileID{modTime: fi.ModTime(), size: fi.Size()}
	}
	return ids, nil
}

// load reads and parses the triple. It reads every file before returning any
// material, so a caller only ever swaps in a complete, usable identity.
func load(f Files) (*Material, error) {
	certName, keyName, caName := f.names()
	certPEM, err := os.ReadFile(f.CertFile)
	if err != nil {
		return nil, fmt.Errorf("tls reload: read %s %s: %w", certName, f.CertFile, err)
	}
	keyPEM, err := os.ReadFile(f.KeyFile)
	if err != nil {
		return nil, fmt.Errorf("tls reload: read %s %s: %w", keyName, f.KeyFile, err)
	}
	caPEM, err := os.ReadFile(f.CAFile)
	if err != nil {
		return nil, fmt.Errorf("tls reload: read %s %s: %w", caName, f.CAFile, err)
	}
	cert, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		return nil, fmt.Errorf("tls reload: %s %s and %s %s are not a usable matching keypair: %w",
			certName, f.CertFile, keyName, f.KeyFile, err)
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(caPEM) {
		return nil, fmt.Errorf("tls reload: %s %s contains no usable certificate", caName, f.CAFile)
	}
	return &Material{Cert: cert, Pool: pool}, nil
}
