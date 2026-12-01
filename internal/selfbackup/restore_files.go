package selfbackup

// File-level half of restore: stage, move the live database aside, and put the
// TOTP key back. Kept separate from the validation logic so both files stay
// inside the architecture budget.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
)

// replaceDatabase stages the backup in the live directory, moves the current
// database and its WAL/SHM sidecars aside, then renames the staged copy into
// place. A failure at any step moves the old files back.
func replaceDatabase(ctx context.Context, o RestoreOptions, src string, result *RestoreResult) error {
	if err := os.MkdirAll(filepath.Dir(o.DBPath), 0o750); err != nil {
		return err
	}
	_ = chownPanel(filepath.Dir(o.DBPath))
	stamp := o.Now().Format("20060102-150405")
	tmp := o.DBPath + ".restore-tmp"
	if err := copyFile(src, tmp, 0o600); err != nil {
		return err
	}
	moved, err := moveLiveAside(o.DBPath, stamp)
	if err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, o.DBPath); err != nil {
		restoreMoved(moved)
		_ = os.Remove(tmp)
		return err
	}
	result.Safety = firstMove(moved)
	_ = chownPanel(o.DBPath)
	return nil
}

type move struct{ from, to string }

func moveLiveAside(db string, stamp string) ([]move, error) {
	var out []move
	for _, suffix := range []string{"", "-wal", "-shm"} {
		from := db + suffix
		if !fileExists(from) {
			continue
		}
		to := db + ".pre-restore-" + stamp + suffix
		if err := os.Rename(from, to); err != nil {
			restoreMoved(out)
			return nil, err
		}
		out = append(out, move{from: from, to: to})
	}
	return out, nil
}

func restoreMoved(moves []move) {
	for i := len(moves) - 1; i >= 0; i-- {
		_ = os.Rename(moves[i].to, moves[i].from)
	}
}

func firstMove(moves []move) string {
	if len(moves) == 0 {
		return ""
	}
	return moves[0].to
}

func restoreAuthKey(o RestoreOptions, src string, result *RestoreResult) error {
	if o.AuthKeyPath == "" {
		return nil
	}
	keySrc := src + ".auth.key"
	if !fileExists(keySrc) {
		return nil
	}
	raw, err := os.ReadFile(keySrc)
	if err != nil {
		return err
	}
	sum := sha256.Sum256(raw)
	if manifest, _, err := validateKeyManifest(src, hex.EncodeToString(sum[:])); err != nil {
		return err
	} else if manifest == "" {
		return nil
	}
	if fileExists(o.AuthKeyPath) {
		backup := o.AuthKeyPath + ".pre-restore-" + o.Now().Format("20060102-150405")
		if err := copyFile(o.AuthKeyPath, backup, 0o600); err == nil {
			result.SafetyKey = backup
		}
	}
	if err := os.MkdirAll(filepath.Dir(o.AuthKeyPath), 0o700); err != nil {
		return err
	}
	_ = os.Chmod(filepath.Dir(o.AuthKeyPath), 0o700)
	_ = chownPanel(filepath.Dir(o.AuthKeyPath))
	if err := writeBytes(o.AuthKeyPath, raw, 0o600); err != nil {
		return err
	}
	_ = chownPanel(o.AuthKeyPath)
	result.AuthKey = true
	return nil
}

// restorePanelConfig puts the backed-up panel.yaml back after the database.
// The current file is copied aside first, so a restore that turns out to be
// the wrong revision can be reversed without a second backup.
func restorePanelConfig(o RestoreOptions, src string, result *RestoreResult) error {
	dst := strings.TrimSpace(o.ConfigPath)
	if dst == "" {
		dst = configPathForDB(o.DBPath)
	}
	if dst == "" {
		return nil
	}
	cfgSrc := src + ".panel.yaml"
	if !fileExists(cfgSrc) {
		return nil
	}
	raw, err := os.ReadFile(cfgSrc)
	if err != nil {
		return err
	}
	sum := sha256.Sum256(raw)
	want, err := manifestConfigHash(src)
	if err != nil {
		return err
	}
	if want == "" {
		return nil
	}
	if !strings.EqualFold(hex.EncodeToString(sum[:]), want) {
		return fmt.Errorf("panel config sha256 mismatch")
	}
	if fileExists(dst) {
		backup := dst + ".pre-restore-" + o.Now().Format("20060102-150405")
		if err := copyFile(dst, backup, 0o600); err == nil {
			result.SafetyCfg = backup
		}
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o750); err != nil {
		return err
	}
	if err := writeBytes(dst, raw, 0o600); err != nil {
		return err
	}
	_ = chownPanel(dst)
	result.Config = true
	return nil
}

func manifestConfigHash(src string) (string, error) {
	raw, err := os.ReadFile(src + ".json")
	if err != nil {
		return "", nil
	}
	var m Manifest
	if err := json.Unmarshal(raw, &m); err != nil {
		return "", err
	}
	return m.ConfigSHA256, nil
}

func validateKeyManifest(src, got string) (string, string, error) {
	raw, err := os.ReadFile(src + ".json")
	if err != nil {
		return "", "", nil
	}
	var m Manifest
	if err := json.Unmarshal(raw, &m); err != nil {
		return "", "", err
	}
	if m.AuthKeySHA256 == "" {
		return "", "", nil
	}
	if !strings.EqualFold(m.AuthKeySHA256, got) {
		return "", "", fmt.Errorf("auth key sha256 mismatch")
	}
	return m.AuthKeyFile, m.AuthKeySHA256, nil
}

func copyFile(src, dst string, mode os.FileMode) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		_ = os.Remove(dst)
		return err
	}
	if err := out.Sync(); err != nil {
		out.Close()
		_ = os.Remove(dst)
		return err
	}
	return out.Close()
}

func chownPanel(path string) error {
	u, err := user.Lookup("saopanel")
	if err != nil {
		return err
	}
	uid, err := strconv.Atoi(u.Uid)
	if err != nil {
		return err
	}
	gid, err := strconv.Atoi(u.Gid)
	if err != nil {
		return err
	}
	return os.Chown(path, uid, gid)
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}
