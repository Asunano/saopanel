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
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

// Manifest is one installable application (06 §5.1).
type Manifest struct {
	ID      string `yaml:"id"`
	Name    string `yaml:"name"`
	Version string `yaml:"version"`
	Build   string `yaml:"build"`
	// Kind is service for a systemd-managed binary, webapp for an application
	// served by a managed PHP site. The zero value is service so every manifest
	// written before this field existed keeps its meaning.
	Kind         string    `yaml:"kind,omitempty"`
	Runtime      Runtime   `yaml:"runtime"`
	Web          *Web      `yaml:"web,omitempty"`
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

// KindService and KindWebApp are the two package shapes the store understands.
const (
	KindService = "service"
	KindWebApp  = "webapp"
)

// Web describes a PHP application the store installs as a site.
type Web struct {
	// Root is the document root the site module creates. Absolute, under the
	// web root; the site module re-checks it.
	Root string `yaml:"root"`
	// Auth is the site authentication mode. Only basic is supported.
	Auth string `yaml:"auth"`
	// TLS requires a certificate before install completes.
	TLS bool `yaml:"tls"`
	// HSTS is rendered into the TLS block only when the operator enables it.
	HSTS bool `yaml:"hsts"`
	// AdminOnly is a product promise; the API checks the caller's role.
	AdminOnly bool `yaml:"admin_only"`
	// PHPVersion is the PHP runtime the site renders against.
	PHPVersion string `yaml:"php_version,omitempty"`
}

// Install describes where the artefact comes from.
//
// A release that ships one architecture fills the flat URL/SHA256/Size. A
// release that ships more than one fills Artefacts instead, because the checksum
// and the size belong to the bytes: one flat sha256 cannot describe two
// tarballs. Two manifest *files* would be the other way to say it, and that was
// the first attempt — it gives the store two cards for one app, and find()
// answers with whichever file ReadDir returned first.
type Install struct {
	Type      string     `yaml:"type"`
	URL       string     `yaml:"url"`
	Mirrors   []string   `yaml:"mirrors"`
	SHA256    string     `yaml:"sha256"`
	Size      int64      `yaml:"size"`
	Artefacts []Artefact `yaml:"artefacts,omitempty"`
}

// Artefact is one architecture's bytes: where they are, how big, and the only
// checksum that is allowed to match.
type Artefact struct {
	Arch   string `yaml:"arch"`
	URL    string `yaml:"url"`
	SHA256 string `yaml:"sha256"`
	Size   int64  `yaml:"size"`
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

// PrefixPlaceholder is the app version directory as resolved by the installer.
// A manifest must not spell the deployment's absolute apps root: that path
// changes with --data, while the version directory does not.
const PrefixPlaceholder = "{prefix}"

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
		if err := validateUninstallPath(p); err != nil {
			return err
		}
	}
	return nil
}

// validateUninstallPath accepts three shapes:
//
//   - {prefix} or a path below it, resolved to this app's version directory;
//   - a path relative to this app's root, resolved by the installer;
//   - an absolute path, for the unit the installer already checks by exact
//     name and for manifests written before the placeholder existed.
//
// The manifest package can reject shape and escape attempts here. The
// installer still checks that the resolved path is this app's tree or unit.
func validateUninstallPath(p string) error {
	if strings.ContainsAny(p, "\x00\r\n") {
		return fmt.Errorf("uninstall.remove %q contains a control character", p)
	}
	if p == PrefixPlaceholder || strings.HasPrefix(p, PrefixPlaceholder+"/") {
		rest := strings.TrimPrefix(strings.TrimPrefix(p, PrefixPlaceholder), "/")
		if rest == "" {
			return nil
		}
		return validateCleanRelative(rest, p)
	}
	if path.IsAbs(p) {
		clean := path.Clean(p)
		if clean != p {
			return fmt.Errorf("uninstall.remove %q is not clean (%s)", p, clean)
		}
		if clean == "/" || clean == "/var" || clean == "/var/www" {
			return fmt.Errorf("uninstall.remove %q is too broad", p)
		}
		for _, part := range strings.Split(clean, "/") {
			if part == ".." {
				return fmt.Errorf("uninstall.remove %q climbs out with ..", p)
			}
		}
		return nil
	}
	return validateCleanRelative(p, p)
}

func validateCleanRelative(p, original string) error {
	if p == "" {
		return fmt.Errorf("uninstall.remove %q is empty", original)
	}
	clean := path.Clean(p)
	if clean != p {
		return fmt.Errorf("uninstall.remove %q is not clean (%s)", original, clean)
	}
	if clean == "." || clean == ".." || strings.HasPrefix(clean, "../") {
		return fmt.Errorf("uninstall.remove %q climbs out with ..", original)
	}
	for _, part := range strings.Split(clean, "/") {
		if part == ".." {
			return fmt.Errorf("uninstall.remove %q climbs out with ..", original)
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
	}
	switch m.Kind {
	case "", KindService:
		m.Kind = KindService
		if m.Web != nil {
			return errors.New("web is only valid for kind webapp")
		}
	case KindWebApp:
		if err := m.Web.validate(); err != nil {
			return err
		}
	default:
		return fmt.Errorf("kind %q: only service or webapp is supported", m.Kind)
	}
	if err := m.Install.validate(); err != nil {
		return err
	}
	if m.Kind == KindWebApp {
		if m.Runtime.Executable != "" || len(m.Services) > 0 {
			return errors.New("a webapp has no service runtime; use web instead")
		}
	} else {
		if err := m.Runtime.Validate(); err != nil {
			return err
		}
	}
	for _, s := range m.Services {
		if !strings.HasPrefix(s.Unit, "saopanel-") {
			return fmt.Errorf("unit %q must start with saopanel- (never nginx.service)", s.Unit)
		}
	}
	return nil
}

func (w *Web) validate() error {
	if w == nil {
		return errors.New("web is required for kind webapp")
	}
	if w.Root == "" || !path.IsAbs(w.Root) || path.Clean(w.Root) != w.Root ||
		strings.Contains(w.Root, "..") {
		return fmt.Errorf("web.root %q must be a clean absolute path", w.Root)
	}
	if w.Auth != "basic" {
		return fmt.Errorf("web.auth %q: only basic is supported", w.Auth)
	}
	if w.PHPVersion == "" {
		w.PHPVersion = "8.3"
	}
	if !regexp.MustCompile(`^\d+\.\d+$`).MatchString(w.PHPVersion) {
		return fmt.Errorf("web.php_version %q is not a PHP version", w.PHPVersion)
	}
	return nil
}

// IsWebApp reports whether this package is installed as a PHP site.
func (m Manifest) IsWebApp() bool { return m.Kind == KindWebApp }

// validate refuses an install block the fetcher would have to guess about: one
// described artefact, or a table of them with a checksum and a size each.
func (i Install) validate() error {
	if len(i.Artefacts) == 0 {
		switch {
		case i.URL == "":
			return errors.New("install.url is required")
		case !shaRe.MatchString(strings.ToLower(i.SHA256)):
			return errors.New("install.sha256 must be 64 hex characters measured from the artefact")
		case i.Size <= 0:
			return errors.New("install.size must be the artefact size in bytes")
		}
		if strings.Contains(i.URL, "<") {
			return errors.New("install.url still carries a template placeholder")
		}
		return nil
	}
	if i.URL != "" || i.SHA256 != "" || i.Size != 0 {
		return errors.New("install: use either url/sha256/size or artefacts, not both")
	}
	seen := map[string]bool{}
	for _, a := range i.Artefacts {
		arch := NormaliseArch(a.Arch)
		switch {
		case a.Arch == "" || (arch != "amd64" && arch != "arm64"):
			return fmt.Errorf("install.artefacts: arch %q is not amd64 or arm64", a.Arch)
		case seen[arch]:
			return fmt.Errorf("install.artefacts: %s is listed twice", arch)
		case a.URL == "" || strings.Contains(a.URL, "<"):
			return fmt.Errorf("install.artefacts[%s]: url is empty or still a placeholder", arch)
		case !strings.HasSuffix(a.URL, "-linux-"+arch+".tar.gz"):
			return fmt.Errorf("install.artefacts[%s]: url does not end in -linux-%s.tar.gz", arch, arch)
		case !shaRe.MatchString(strings.ToLower(a.SHA256)):
			return fmt.Errorf("install.artefacts[%s]: sha256 must be 64 hex characters", arch)
		case a.Size <= 0:
			return fmt.Errorf("install.artefacts[%s]: size must be the artefact size in bytes", arch)
		}
		seen[arch] = true
	}
	return nil
}

// artefactFor resolves one host architecture to the bytes that belong on it.
// The flat form is read back out of the URL's file name, so both shapes answer
// the same question the same way.
func (i Install) artefactFor(arch string) (Artefact, bool) {
	want := NormaliseArch(arch)
	if len(i.Artefacts) == 0 {
		if !archRe.MatchString(i.URL) || !strings.Contains(i.URL, "-linux-"+want+".tar.gz") {
			return Artefact{}, false
		}
		return Artefact{Arch: want, URL: i.URL, SHA256: i.SHA256, Size: i.Size}, true
	}
	for _, a := range i.Artefacts {
		if NormaliseArch(a.Arch) == want {
			a.Arch = want
			return a, true
		}
	}
	return Artefact{}, false
}

// ArtefactFor is artefactFor for callers outside this package (the installer
// needs the size and the checksum of exactly one file).
func (m Manifest) ArtefactFor(arch string) (Artefact, bool) { return m.Install.artefactFor(arch) }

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

// Compatible reports whether this release has bytes for arch. A release whose
// only artefact is amd64 is not installable on arm64 even if those bytes would
// run under emulation: the service would then be emulated for its whole life.
func (m Manifest) Compatible(arch string) error {
	want := NormaliseArch(arch)
	if len(m.Install.Artefacts) == 0 && !archRe.MatchString(m.Install.URL) {
		return fmt.Errorf("manifest url does not name an architecture")
	}
	if _, ok := m.Install.artefactFor(want); !ok {
		return fmt.Errorf("this release has no artefact for %s", want)
	}
	return nil
}

// Sources returns the URLs to try, in order: the canonical URL first, then the
// mirrors. Duplicates are removed so a mirror list that repeats the original
// does not double the timeout a user waits through. Every source is rewritten to
// this host's artefact name, so a mirror that lists the release directory (or
// the other architecture's file) still yields the right file.
func (m Manifest) Sources(arch string) []string {
	art, ok := m.Install.artefactFor(arch)
	if !ok {
		return nil
	}
	artefact := m.Artefact(arch)
	out := make([]string, 0, len(m.Install.Mirrors)+1)
	seen := map[string]bool{}
	add := func(u string) {
		u = strings.TrimSpace(u)
		if u == "" {
			return
		}
		u = dirOf(u) + "/" + artefact
		if seen[u] {
			return
		}
		seen[u] = true
		out = append(out, u)
	}
	add(art.URL)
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
