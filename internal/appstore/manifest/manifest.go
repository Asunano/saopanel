// Package manifest reads the application manifests the panel ships with.
//
// A manifest is a promise: a version, an artefact per architecture, a checksum and the exact list of things uninstall may delete. Everything the installer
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

// Install kinds. An empty kind is the historical one: a manifest that describes
// a service. "files" puts files on disk for something that is already running
// (phpMyAdmin into the web server that serves it), so it has no unit, no ports
// and no config test.
const (
	KindService = "systemd"
	KindFiles   = "files"
)

// Manifest is one installable application (06 §5.1).
type Manifest struct {
	ID      string `yaml:"id"`
	Name    string `yaml:"name"`
	Version string `yaml:"version"`
	Build   string `yaml:"build"`
	// Kind is the install shape: KindService (the default) or KindFiles.
	Kind         string      `yaml:"kind,omitempty"`
	Runtime      Runtime     `yaml:"runtime"`
	Docker       *DockerSpec `yaml:"docker,omitempty"`
	Summary      string      `yaml:"summary"`
	Homepage     string      `yaml:"homepage"`
	Install      Install     `yaml:"install"`
	Capabilities []string    `yaml:"capabilities"`
	// Ports are the TCP ports this app expects something to listen on. For a
	// service that is its own unit; for a files app it is the server that serves
	// the files (nginx), and it is what the panel turns into a link.
	Ports []int `yaml:"ports,omitempty"`
	// Requires names the capabilities this app needs before it can run: a web
	// server, a PHP runtime, a database. The store refuses an install whose
	// requirements are unmet instead of unpacking something that cannot work.
	Requires  []string  `yaml:"requires,omitempty"`
	Services  []Service `yaml:"services"`
	Uninstall Uninstall `yaml:"uninstall"`

	// Path is where this manifest was read from. Not part of the file: it exists
	// so a failed plan can say which file it came from, and so the agent can log
	// the sha256 of the exact bytes it is acting on.
	Path string `yaml:"-"`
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
	// Render lists the templates to fill after unpacking (a config file with a
	// generated secret, typically). Optional: most apps ship their own config.
	Render []Render `yaml:"render,omitempty"`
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
	// Two parts is a version too: PostgreSQL releases 16.3, nginx 1.31.9. The
	// rule is "numbers, dot-separated", not "exactly three of them".
	versionRe = regexp.MustCompile(`^[0-9]+\.[0-9]+(\.[0-9]+){0,2}$`)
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
// IsFiles reports whether this app is files only (no unit, no ports).
func (m Manifest) IsFiles() bool { return m.Kind == KindFiles }

// IsDocker reports whether this app's process is a managed container.
func (m Manifest) IsDocker() bool { return m.Runtime.Kind == "docker" }

// Validate rejects anything the installer would have to guess about.
func (m Manifest) Validate() error {
	if err := m.validateIdentity(); err != nil {
		return err
	}
	if m.IsDocker() {
		if m.Kind == KindFiles {
			return errors.New("kind files cannot also use runtime docker")
		}
		if strings.TrimSpace(m.Runtime.Executable) != "" {
			return errors.New("runtime docker must not declare runtime.executable")
		}
		if m.Docker == nil {
			return errors.New("runtime docker requires a docker block")
		}
		if err := m.Docker.Validate(m.ID); err != nil {
			return err
		}
		if m.Install.Type != "" || m.Install.URL != "" || m.Install.SHA256 != "" ||
			m.Install.Size != 0 || len(m.Install.Artefacts) != 0 {
			return errors.New("runtime docker does not install a tarball; remove install")
		}
	} else {
		if m.Install.Type != "tarball" {
			return fmt.Errorf("install.type %q: only tarball is supported in v0", m.Install.Type)
		}
		if err := m.Install.validate(); err != nil {
			return err
		}
	}
	if err := m.Runtime.Validate(); err != nil {
		return err
	}
	if m.IsFiles() {
		// A files app is served by something else: an executable here would be a
		// second, unowned process.
		if strings.TrimSpace(m.Runtime.Executable) != "" {
			return errors.New("kind files must not declare runtime.executable; nothing is started")
		}
	}
	for _, port := range m.Ports {
		if port < 1 || port > 65535 {
			return fmt.Errorf("ports: %d is not a TCP port", port)
		}
	}
	for _, s := range m.Services {
		if !strings.HasPrefix(s.Unit, "saopanel-") {
			return fmt.Errorf("unit %q must start with saopanel- (never nginx.service)", s.Unit)
		}
	}
	if err := validateRequires(m.Requires); err != nil {
		return err
	}
	return nil
}

func (m Manifest) validateIdentity() error {
	switch {
	case m.ID == "":
		return errors.New("id is required")
	case m.Kind != "" && m.Kind != KindService && m.Kind != KindFiles:
		return fmt.Errorf("kind %q: only %q and %q are supported", m.Kind, KindService, KindFiles)
	case m.Version == "" || !versionRe.MatchString(m.Version):
		return fmt.Errorf("version %q is not x.y.z (up to four numeric parts)", m.Version)
	case m.Build == "" || !buildRe.MatchString(m.Build):
		return fmt.Errorf("build %q is not sao-r<n>", m.Build)
	}
	return nil
}

// capabilityPattern is what a capability name may look like. The same shape the
// manifests already use for what they provide (php83_fpm, web-server, mysql).
var capabilityPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,31}$`)

// validateRequires refuses a requirement no provider could ever name.
func validateRequires(list []string) error {
	for _, r := range list {
		if !capabilityPattern.MatchString(r) {
			return fmt.Errorf("requires %q is not a capability name", r)
		}
	}
	return nil
}

// validate refuses an install block the fetcher would have to guess about: one
// described artefact, or a table of them with a checksum and a size each.
func (i Install) validate() error {
	for _, r := range i.Render {
		if err := r.validate(); err != nil {
			return err
		}
	}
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
	if m.IsDocker() {
		// A container image is multi-architecture; the daemon resolves it.
		return nil
	}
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
