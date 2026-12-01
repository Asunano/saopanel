package index

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"path"
	"regexp"
	"strings"
	"time"

	"saopanel/internal/appstore/manifest"
)

var (
	appIDPattern        = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)
	manifestFilePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,158}\.yaml$`)
	shaPattern          = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

func parseIndex(raw []byte) (Index, error) {
	if len(raw) == 0 {
		return Index{}, errors.New("index is empty")
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	var idx Index
	if err := dec.Decode(&idx); err != nil {
		return Index{}, err
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		if err == nil {
			return Index{}, errors.New("index contains more than one JSON value")
		}
		return Index{}, err
	}
	if idx.Version != Version {
		return Index{}, fmt.Errorf("version %d is not supported", idx.Version)
	}
	if idx.GeneratedAt.IsZero() {
		return Index{}, errors.New("generated_at is required")
	}
	if len(idx.Apps) == 0 {
		return Index{}, errors.New("apps must not be empty")
	}
	if len(idx.Apps) > MaxApps {
		return Index{}, fmt.Errorf("apps contains %d entries, limit is %d", len(idx.Apps), MaxApps)
	}
	ids, files := map[string]bool{}, map[string]bool{}
	for i := range idx.Apps {
		if err := validateApp(&idx.Apps[i]); err != nil {
			return Index{}, fmt.Errorf("apps[%d]: %w", i, err)
		}
		app := idx.Apps[i]
		if ids[app.ID] {
			return Index{}, fmt.Errorf("duplicate app id %q", app.ID)
		}
		key := strings.ToLower(app.Manifest)
		if files[key] {
			return Index{}, fmt.Errorf("duplicate manifest file %q", app.Manifest)
		}
		ids[app.ID], files[key] = true, true
	}
	return idx, nil
}

func validateApp(app *App) error {
	if !appIDPattern.MatchString(app.ID) {
		return fmt.Errorf("id %q is not a lowercase slug", app.ID)
	}
	if err := validateManifestName(app.Manifest); err != nil {
		return err
	}
	sha := strings.ToLower(strings.TrimSpace(app.SHA256))
	if !shaPattern.MatchString(sha) {
		return fmt.Errorf("manifest %q sha256 must be 64 hex characters", app.Manifest)
	}
	app.SHA256 = sha
	return nil
}

func validateManifestName(name string) error {
	if name == "" || len(name) > 160 {
		return errors.New("manifest file name is empty or too long")
	}
	if strings.ContainsAny(name, `/\`+"\x00\r\n") {
		return fmt.Errorf("manifest %q contains a path separator or control character", name)
	}
	if !manifestFilePattern.MatchString(name) || path.Base(name) != name {
		return fmt.Errorf("manifest %q is not a plain .yaml file name", name)
	}
	return nil
}

func sha256Hex(raw []byte) string {
	sum := sha256Sum(raw)
	return hex.EncodeToString(sum[:])
}

func validateManifestFile(file, wantID string) (manifest.Manifest, error) {
	mf, err := manifest.Load(file)
	if err != nil {
		return manifest.Manifest{}, err
	}
	if mf.ID != wantID {
		return manifest.Manifest{}, fmt.Errorf("manifest id %q does not match index id %q", mf.ID, wantID)
	}
	if err := validateManifestURLs(mf); err != nil {
		return manifest.Manifest{}, err
	}
	return mf, nil
}

func validateManifestURLs(mf manifest.Manifest) error {
	urls := []string{mf.Install.URL}
	urls = append(urls, mf.Install.Mirrors...)
	for _, a := range mf.Install.Artefacts {
		urls = append(urls, a.URL)
	}
	for _, raw := range urls {
		if strings.TrimSpace(raw) == "" {
			continue
		}
		u, err := url.Parse(raw)
		if err != nil {
			return fmt.Errorf("installation URL is invalid: %w", err)
		}
		if err := validateFetchURL(u); err != nil {
			return fmt.Errorf("installation URL %q: %w", raw, err)
		}
	}
	return nil
}

func cacheTime(raw string) (string, error) {
	if strings.TrimSpace(raw) == "" {
		return "", errors.New("cached timestamp is empty")
	}
	t, err := time.Parse(time.RFC3339, raw)
	if err != nil {
		return "", err
	}
	return t.UTC().Format(time.RFC3339), nil
}

// sha256Sum is a tiny seam so validate.go does not need to join cache.go's
// imports for one call; the algorithm is still crypto/sha256.
func sha256Sum(raw []byte) [32]byte { return sha256.Sum256(raw) }

func pathBase(p string) string { return path.Base(p) }
