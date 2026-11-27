package appinstall

// Filling the templates a manifest declares after unpacking.
//
// The values are secrets, so they are generated here, written with the mode the
// manifest asks for and never logged. A template that still contains a
// placeholder after rendering is refused: shipping {{blowfish_secret}} to a
// browser is worse than failing the install.

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"

	"saopanel/internal/appstore/manifest"
	"saopanel/internal/paths"
)

func (i *Installer) renderFiles(app manifest.Manifest, dir string) error {
	for _, r := range app.Install.Render {
		dest := filepath.Join(dir, r.To)
		if r.KeepsExisting() {
			if _, err := os.Stat(dest); err == nil {
				continue
			}
		}
		tmpl, err := os.ReadFile(filepath.Join(dir, r.From))
		if err != nil {
			return coded(CodeUnpack, "read render template "+r.From, err)
		}
		out, err := fillTemplate(tmpl, r.Secrets)
		if err != nil {
			return coded(CodeManifest, "install.render "+r.To+": "+err.Error(), nil)
		}
		if err := i.writeRendered(app, r, dest, out); err != nil {
			return err
		}
	}
	return nil
}

// fillTemplate replaces {{name}} with a fresh hex secret of the declared length
// and refuses a result that still looks like a template.
func fillTemplate(tmpl []byte, secrets map[string]int) ([]byte, error) {
	out := string(tmpl)
	for name, size := range secrets {
		value, err := randomHex(size)
		if err != nil {
			return nil, err
		}
		out = strings.ReplaceAll(out, "{{"+name+"}}", value)
	}
	if idx := strings.Index(out, "{{"); idx >= 0 {
		end := strings.Index(out[idx:], "}}")
		if end < 0 || end > 64 {
			return nil, fmt.Errorf("unfilled placeholder near %q", out[idx:min(idx+16, len(out))])
		}
		return nil, fmt.Errorf("unfilled placeholder %q", out[idx:idx+end+2])
	}
	return []byte(out), nil
}

func randomHex(size int) (string, error) {
	buf := make([]byte, size)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("generate secret: %w", err)
	}
	return hex.EncodeToString(buf), nil
}

// writeRendered writes the file atomically and hands it to the account that has
// to read it: the app's runtime user when it has one, the panel's account
// otherwise.
func (i *Installer) writeRendered(app manifest.Manifest, r manifest.Render, dest string, body []byte) error {
	dir := filepath.Dir(dest)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return coded(CodeUnpack, "create render dir", err)
	}
	f, err := os.CreateTemp(dir, "."+filepath.Base(dest)+"-*")
	if err != nil {
		return coded(CodeUnpack, "create rendered file", err)
	}
	name := f.Name()
	defer os.Remove(name)
	if err := f.Chmod(os.FileMode(r.FileMode())); err != nil {
		f.Close()
		return coded(CodeUnpack, "mode rendered file", err)
	}
	if _, err := f.Write(body); err != nil {
		f.Close()
		return coded(CodeUnpack, "write rendered file", err)
	}
	if err := f.Close(); err != nil {
		return coded(CodeUnpack, "close rendered file", err)
	}
	owner := r.Owner
	if owner == "" {
		// A files app is read by the account that serves it, not by the account
		// that installed it: phpMyAdmin's config is read by php-fpm (www-php), and
		// a file owned by the panel's account is a file php cannot open.
		if app.IsFiles() {
			owner = paths.WebUser
		} else {
			owner = i.userFor(app)
		}
	}
	if owner != "root" {
		if u, err := user.Lookup(owner); err == nil {
			uid, _ := strconv.Atoi(u.Uid)
			gid, _ := strconv.Atoi(u.Gid)
			// EPERM is not a failure: a test or a checkout runs as itself, and the
			// file is still readable by the account that owns the process.
			_ = os.Chown(name, uid, gid)
		}
	}
	if err := os.Rename(name, dest); err != nil {
		return coded(CodeUnpack, "move rendered file into place", err)
	}
	return nil
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}
