// Package manifest reads the application manifests the panel ships with.
//
// A manifest is a promise: a version, an artefact per architecture, a checksum
// and the exact list of things uninstall may delete. Everything the installer
// needs is here, so installing is a mechanical read of one document rather than
// a sequence of guesses about a tarball's contents.
package manifest

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

// Manifest is one installable application (06 §5.1).
type Manifest struct {
	ID           string    `yaml:"id"`
	Name         string    `yaml:"name"`
	Version      string    `yaml:"version"`
	Build        string    `yaml:"build"`
	Runtime      string    `yaml:"runtime"`
	Summary      string    `yaml:"summary"`
	Homepage     string    `yaml:"homepage"`
	Install      Install   `yaml:"install"`
	Capabilities []string  `yaml:"capabilities"`
	Services     []Service `yaml:"services"`
	Uninstall    Uninstall `yaml:"uninstall"`

	// Path is where this manifest was read from. Not part of the file: it exists
	// so a failed plan can say which file it came from, and so the agent can log
	// the sha256 of the exact bytes it is acting on.
	Path string `yaml:"-"`
}

// Install describes where the artefact comes from.
type Install struct {
	Type    string   `yaml:"type"`
	URL     string   `yaml:"url"`
	Mirrors []string `yaml:"mirrors"`
	SHA256  string   `yaml:"sha256"`
	Size    int64    `yaml:"size"`
}

// Service is a unit the app runs.
type Service struct {
	Unit  string `yaml:"unit"`
	Ports []int  `yaml:"ports"`
}

// Uninstall is the only part of an app's footprint the panel may delete. What
// is not listed here — and everything in Keep — survives an uninstall, which is
// how reinstalling keeps a config byte-identical.
type Uninstall struct {
	Remove []string `yaml:"remove"`
	Keep   []string `yaml:"keep"`
}

var (
	versionRe = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+$`)
	buildRe   = regexp.MustCompile(`^sao-r[0-9]+$`)
	shaRe     = regexp.MustCompile(`^[0-9a-f]{64}$`)
	archRe    = regexp.MustCompile(`-linux-(amd64|arm64)\.tar\.gz$`)
)

// LoadDir reads every *.yaml in dir. A missing directory is not an error: a
// panel with no app packages still starts, it just has an empty store.
func LoadDir(dir string) ([]Manifest, error) {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("appstore: read %s: %w", dir, err)
	}
	var out []Manifest
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".yaml") {
			continue
		}
		m, err := Load(filepath.Join(dir, e.Name()))
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

// Load parses and validates one manifest.
func Load(path string) (Manifest, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return Manifest{}, err
	}
	var m Manifest
	dec := yaml.NewDecoder(strings.NewReader(string(raw)))
	dec.KnownFields(true) // a typo is a broken release, not a silent default
	if err := dec.Decode(&m); err != nil {
		return Manifest{}, fmt.Errorf("appstore: %s: %w", filepath.Base(path), err)
	}
	m.Path = path
	if err := m.Validate(); err != nil {
		return Manifest{}, fmt.Errorf("appstore: %s: %w", filepath.Base(path), err)
	}
	if err := m.ValidateUninstallPlan(); err != nil {
		return Manifest{}, fmt.Errorf("appstore: %s: %w", filepath.Base(path), err)
	}
	return m, nil
}

// Validate rejects anything the installer would have to guess about.
// ValidateUninstallPlan checks the shape of the removal list. It cannot know
// whether a path is under this deployment's apps root (the installer does, and
// checks that separately), but it can refuse a list that is empty, relative or
// tries to climb out with "..".
func (m Manifest) ValidateUninstallPlan() error {
	if len(m.Uninstall.Remove) == 0 {
		return fmt.Errorf("uninstall.remove is empty: an uninstall that removes nothing is a lie")
	}
	for _, p := range m.Uninstall.Remove {
		if !filepath.IsAbs(p) {
			return fmt.Errorf("uninstall.remove %q is not absolute", p)
		}
		clean := filepath.Clean(p)
		if clean != p {
			return fmt.Errorf("uninstall.remove %q is not clean (%s)", p, clean)
		}
		for _, part := range strings.Split(clean, "/") {
			if part == ".." {
				return fmt.Errorf("uninstall.remove %q climbs out with ..", p)
			}
		}
	}
	return nil
}

func (m Manifest) Validate() error {
	switch {
	case m.ID == "":
		return errors.New("id is required")
	case m.Version == "" || !versionRe.MatchString(m.Version):
		return fmt.Errorf("version %q is not x.y.z", m.Version)
	case m.Build == "" || !buildRe.MatchString(m.Build):
		return fmt.Errorf("build %q is not sao-r<n>", m.Build)
	case m.Install.Type != "tarball":
		return fmt.Errorf("install.type %q: only tarball is supported in v0", m.Install.Type)
	case m.Install.URL == "":
		return errors.New("install.url is required")
	case !shaRe.MatchString(strings.ToLower(m.Install.SHA256)):
		return errors.New("install.sha256 must be 64 hex characters measured from the artefact")
	case m.Install.Size <= 0:
		return errors.New("install.size must be the artefact size in bytes")
	}
	for _, s := range m.Services {
		if !strings.HasPrefix(s.Unit, "saopanel-") {
			return fmt.Errorf("unit %q must start with saopanel- (never nginx.service)", s.Unit)
		}
	}
	for _, path := range m.Uninstall.Remove {
		if !strings.HasPrefix(path, "/") {
			return fmt.Errorf("uninstall.remove %q must be absolute", path)
		}
		if path == "/" || path == "/var" || path == "/var/www" {
			return fmt.Errorf("uninstall.remove %q is too broad", path)
		}
	}
	if strings.Contains(m.Install.URL, "<") {
		return errors.New("install.url still carries a template placeholder")
	}
	return nil
}

// Artefact is the file name for one architecture.
func (m Manifest) Artefact(arch string) string {
	return fmt.Sprintf("%s-%s-%s-linux-%s.tar.gz", m.ID, m.Version, m.Build, NormaliseArch(arch))
}

// NormaliseArch maps Go's GOARCH names onto the artefact names.
func NormaliseArch(arch string) string {
	switch arch {
	case "x86_64", "amd64":
		return "amd64"
	case "aarch64", "arm64", "armv8":
		return "arm64"
	}
	return arch
}

// Compatible reports whether this manifest can be installed on arch, by
// checking the artefact name it advertises. A manifest whose URL says amd64 is
// not installable on arm64 even if the bytes would run under emulation: the
// service would then be emulated for its whole life.
func (m Manifest) Compatible(arch string) error {
	want := NormaliseArch(arch)
	if !archRe.MatchString(m.Install.URL) {
		return fmt.Errorf("manifest url does not name an architecture")
	}
	if !strings.Contains(m.Install.URL, "-linux-"+want+".tar.gz") {
		return fmt.Errorf("artefact is for another architecture (this host is %s)", want)
	}
	return nil
}

// Sources returns the URLs to try, in order: the canonical URL first, then the
// mirrors. Duplicates are removed so a mirror list that repeats the original
// does not double the timeout a user waits through.
func (m Manifest) Sources(arch string) []string {
	artefact := m.Artefact(arch)
	out := make([]string, 0, len(m.Install.Mirrors)+1)
	seen := map[string]bool{}
	add := func(u string) {
		u = strings.TrimSpace(u)
		if u == "" || seen[u] {
			return
		}
		seen[u] = true
		out = append(out, dirOf(u)+"/"+artefact)
	}
	add(m.Install.URL)
	for _, mirror := range m.Install.Mirrors {
		add(mirror)
	}
	return out
}

// Dir is the versioned directory name: "<version>-<build>".
func (m Manifest) Dir() string { return m.Version + "-" + m.Build }

func dirOf(u string) string {
	if i := strings.LastIndexByte(u, '/'); i > 0 {
		return u[:i]
	}
	return u
}
