package update

// versions.json is the signed release feed (06 §5.1). Its shape is fixed:
// the panel verifies the signature over these exact bytes before decoding.

import (
	"encoding/hex"
	"fmt"
	"net"
	"net/url"
)

// Asset is one architecture's package.
type Asset struct {
	SHA256 string `json:"sha256"`
	URL    string `json:"url"`
}

// Release is one version in the feed.
type Release struct {
	Version    string           `json:"version"`
	ReleasedAt string           `json:"released_at"`
	Notes      string           `json:"notes"`
	Arch       map[string]Asset `json:"arch"`
}

// Manifest is the decoded versions.json.
type Manifest struct {
	Version     int       `json:"version"`
	GeneratedAt string    `json:"generated_at"`
	Channel     string    `json:"channel"`
	Versions    []Release `json:"versions"`
}

// ManifestFormat is the only accepted manifest version.
const ManifestFormat = 1

// Validate rejects a feed the panel cannot reason about. Signature checks
// happen before this, so a failure here means the publisher shipped a
// well-signed but malformed feed.
func (m *Manifest) Validate() error {
	if m.Version != ManifestFormat {
		return fmt.Errorf("versions.json: unsupported format %d", m.Version)
	}
	if m.Channel != "stable" && m.Channel != "beta" {
		return fmt.Errorf("versions.json: channel must be stable or beta")
	}
	if len(m.Versions) == 0 || len(m.Versions) > 200 {
		return fmt.Errorf("versions.json: versions must contain 1..200 entries")
	}
	seen := make(map[string]bool, len(m.Versions))
	for i := range m.Versions {
		r := &m.Versions[i]
		if _, err := ParseVersion(r.Version); err != nil {
			return fmt.Errorf("versions.json: entry %d: %w", i, err)
		}
		if seen[r.Version] {
			return fmt.Errorf("versions.json: duplicate version %q", r.Version)
		}
		seen[r.Version] = true
		if len(r.Notes) > 64<<10 {
			return fmt.Errorf("versions.json: entry %q notes are too long", r.Version)
		}
		if err := validateArch(r.Arch); err != nil {
			return fmt.Errorf("versions.json: entry %q: %w", r.Version, err)
		}
	}
	return nil
}

func validateArch(assets map[string]Asset) error {
	if len(assets) == 0 {
		return fmt.Errorf("arch is empty")
	}
	for arch, asset := range assets {
		switch arch {
		case "amd64", "arm64", "armv7":
		default:
			return fmt.Errorf("unsupported arch %q", arch)
		}
		if len(asset.SHA256) != 64 {
			return fmt.Errorf("arch %s: sha256 must be 64 hex characters", arch)
		}
		if _, err := hex.DecodeString(asset.SHA256); err != nil {
			return fmt.Errorf("arch %s: sha256 is not hex", arch)
		}
		if err := validateAssetURL(asset.URL); err != nil {
			return fmt.Errorf("arch %s: %w", arch, err)
		}
	}
	return nil
}

func validateAssetURL(raw string) error {
	if len(raw) > 2048 {
		return fmt.Errorf("url is too long")
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return fmt.Errorf("url is invalid")
	}
	switch u.Scheme {
	case "https":
		return nil
	case "http":
		host := u.Hostname()
		if host == "localhost" {
			return nil
		}
		if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
			return nil
		}
	}
	return fmt.Errorf("url must use https")
}

// Analysis is the comparison between the feed and this installation.
type Analysis struct {
	Release          *Release
	Latest           string
	Available        bool
	DowngradeBlocked bool
	Reason           string
}

// Analyze picks the highest release that has this architecture and compares it
// with the running version. A lower major version is refused rather than
// offered as a "downgrade": schema migrations are not reversible.
func Analyze(m *Manifest, channel, current, arch string) Analysis {
	if m == nil {
		return Analysis{Reason: "not_checked"}
	}
	if m.Channel != channel {
		return Analysis{Reason: "channel_mismatch"}
	}
	var best *Release
	var bestVersion Version
	for i := range m.Versions {
		r := &m.Versions[i]
		if _, ok := r.Arch[arch]; !ok {
			continue
		}
		v, err := ParseVersion(r.Version)
		if err != nil {
			continue
		}
		if best == nil || Compare(v, bestVersion) > 0 {
			best, bestVersion = r, v
		}
	}
	if best == nil {
		return Analysis{Reason: "no_asset_for_arch"}
	}
	out := Analysis{Release: best, Latest: best.Version}
	cur, err := ParseVersion(current)
	if err != nil {
		out.Reason = "invalid_current_version"
		return out
	}
	if bestVersion.Major < cur.Major {
		out.DowngradeBlocked = true
		out.Reason = "downgrade_blocked"
		return out
	}
	switch c := Compare(bestVersion, cur); {
	case c > 0:
		out.Available = true
		out.Reason = ""
	case c == 0:
		out.Reason = "up_to_date"
	default:
		out.Reason = "no_newer_version"
	}
	return out
}

