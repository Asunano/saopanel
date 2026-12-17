package update

import "strings"

// Settings is the subset of config.update the checker needs. Keeping it a
// plain struct avoids importing internal/config from this package (rule 3) and
// lets tests construct a policy directly.
type Settings struct {
	Enabled       bool   `json:"enabled"`
	AutoInstall   bool   `json:"auto_install"`
	Channel       string `json:"channel"`
	URL           string `json:"url"`
	PubKey        string `json:"pubkey"`
	IntervalHours int    `json:"interval_hours"`
	MirrorMode    string `json:"mirror_mode,omitempty"`
}

func (s Settings) url() string {
	channel := s.Channel
	if channel == "" {
		channel = "stable"
	}
	return strings.ReplaceAll(s.URL, "{channel}", channel)
}

// Status is what GET /api/settings/update and the UI render.
type Status struct {
	Current          string           `json:"current"`
	Arch             string           `json:"arch"`
	Channel          string           `json:"channel"`
	Enabled          bool             `json:"enabled"`
	AutoInstall      bool             `json:"auto_install"`
	Available        bool             `json:"available"`
	Latest           string           `json:"latest"`
	CheckedAt        string           `json:"checked_at"`
	LastSuccessAt    string           `json:"last_success_at"`
	Error            string           `json:"error"`
	Notes            string           `json:"notes"`
	ReleasedAt       string           `json:"released_at"`
	URL              string           `json:"url"`
	ResolvedURL      string           `json:"resolved_url"`
	MirrorMode       string           `json:"mirror_mode"`
	PubKey           string           `json:"pubkey"`
	PubKeySet        bool             `json:"pubkey_set"`
	IntervalHours    int              `json:"interval_hours"`
	Assets           map[string]Asset `json:"assets"`
	DowngradeBlocked bool             `json:"downgrade_blocked"`
	UpgradeCommand   string           `json:"upgrade_command"`
}

// ArchName maps Go's GOARCH to the feed's architecture names. Linux armv7
// binaries report GOARCH=arm, but the release names the package armv7.
func ArchName(goarch string) string {
	switch goarch {
	case "arm":
		return "armv7"
	case "":
		return "amd64"
	default:
		return goarch
	}
}
