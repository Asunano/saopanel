package config

// Log lifecycle and panel self-backup settings.
//
// Both sections are panel.yaml keys, not database rows: they describe how the
// host should behave even when the database is the thing being recovered. The
// structs therefore carry the resolved defaults too, so the HTTP surface and
// the scheduler read exactly the same numbers.

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

// LogLifecycle is the YAML shape. Zero values mean "use the default".
type LogLifecycle struct {
	Enabled    *bool    `yaml:"enabled"`
	Dirs       []string `yaml:"dirs"`
	MaxSizeMB  int      `yaml:"max_size_mb"`
	MaxAgeDays int      `yaml:"max_age_days"`
	KeepFiles  int      `yaml:"keep_files"`
	Compress   *bool    `yaml:"compress"`
	Schedule   string   `yaml:"schedule"`
}

// LogLifecycleSettings is the resolved policy. It is what the manager stores
// and what the agent's GET /v1/logs/lifecycle returns; every field is concrete.
type LogLifecycleSettings struct {
	Enabled    bool     `json:"enabled"`
	Dirs       []string `json:"dirs"`
	MaxSizeMB  int      `json:"max_size_mb"`
	MaxAgeDays int      `json:"max_age_days"`
	KeepFiles  int      `json:"keep_files"`
	Compress   bool     `json:"compress"`
	Schedule   string   `json:"schedule"`
}

// SelfBackup is the YAML shape.
type SelfBackup struct {
	Enabled            *bool  `yaml:"enabled"`
	Dir                string `yaml:"dir"`
	Keep               int    `yaml:"keep"`
	At                 string `yaml:"at"`
	AuditRetentionDays int    `yaml:"audit_retention_days"`
}

// SelfBackupSettings is the resolved policy.
type SelfBackupSettings struct {
	Enabled            bool   `json:"enabled"`
	Dir                string `json:"dir"`
	Keep               int    `json:"keep"`
	At                 string `json:"at"`
	AuditRetentionDays int    `json:"audit_retention_days"`
}

// LogLifecycleSettings resolves the file section against the layout. Empty
// dirs means the two documented roots; an explicit list is used verbatim and
// still validated by the lifecycle manager against its allowed roots.
func (c Config) LogLifecycleSettings(panelLogDir, siteLogDir string) LogLifecycleSettings {
	out := LogLifecycleSettings{
		Enabled:    c.LogLifecycle.Enabled == nil || *c.LogLifecycle.Enabled,
		MaxSizeMB:  c.LogLifecycle.MaxSizeMB,
		MaxAgeDays: c.LogLifecycle.MaxAgeDays,
		KeepFiles:  c.LogLifecycle.KeepFiles,
		Compress:   c.LogLifecycle.Compress == nil || *c.LogLifecycle.Compress,
		Schedule:   strings.ToLower(strings.TrimSpace(c.LogLifecycle.Schedule)),
	}
	if out.MaxSizeMB <= 0 {
		out.MaxSizeMB = 10
	}
	if out.MaxAgeDays <= 0 {
		out.MaxAgeDays = 7
	}
	if out.KeepFiles <= 0 {
		out.KeepFiles = 3
	}
	if out.Schedule == "" {
		out.Schedule = "daily"
	}
	if len(c.LogLifecycle.Dirs) > 0 {
		out.Dirs = append([]string{}, c.LogLifecycle.Dirs...)
	} else {
		out.Dirs = dedupeDirs(panelLogDir, siteLogDir)
	}
	return out
}

// SelfBackupSettings resolves the backup section against the layout.
func (c Config) SelfBackupSettings(defaultDir string) SelfBackupSettings {
	out := SelfBackupSettings{
		Enabled:            c.SelfBackup.Enabled == nil || *c.SelfBackup.Enabled,
		Dir:                strings.TrimSpace(c.SelfBackup.Dir),
		Keep:               c.SelfBackup.Keep,
		At:                 strings.TrimSpace(c.SelfBackup.At),
		AuditRetentionDays: c.SelfBackup.AuditRetentionDays,
	}
	if out.Dir == "" {
		out.Dir = defaultDir
	}
	if out.Keep <= 0 {
		out.Keep = 7
	}
	if out.At == "" {
		out.At = "03:10"
	}
	if out.AuditRetentionDays <= 0 {
		out.AuditRetentionDays = 90
	}
	return out
}

// applyMaintenanceEnv is the log_lifecycle/self_backup half of applyEnv. It is
// separate only so applyEnv stays inside the function budget.
func (c *Config) applyMaintenanceEnv(lookup func(string) (string, bool)) {
	override := func(key string, dst *string) {
		if v, ok := lookup(key); ok {
			if v = strings.TrimSpace(v); v != "" {
				*dst = v
			}
		}
	}
	override("SAOPANEL_LOG_LIFECYCLE_SCHEDULE", &c.LogLifecycle.Schedule)
	override("SAOPANEL_SELF_BACKUP_AT", &c.SelfBackup.At)
	override("SAOPANEL_SELF_BACKUP_DIR", &c.SelfBackup.Dir)
	overrideBoolPtr(lookup, "SAOPANEL_LOG_LIFECYCLE_ENABLED", &c.LogLifecycle.Enabled)
	overrideBoolPtr(lookup, "SAOPANEL_LOG_LIFECYCLE_COMPRESS", &c.LogLifecycle.Compress)
	overrideBoolPtr(lookup, "SAOPANEL_SELF_BACKUP_ENABLED", &c.SelfBackup.Enabled)
	overrideInt(lookup, "SAOPANEL_LOG_LIFECYCLE_MAX_SIZE_MB", &c.LogLifecycle.MaxSizeMB)
	overrideInt(lookup, "SAOPANEL_LOG_LIFECYCLE_MAX_AGE_DAYS", &c.LogLifecycle.MaxAgeDays)
	overrideInt(lookup, "SAOPANEL_LOG_LIFECYCLE_KEEP_FILES", &c.LogLifecycle.KeepFiles)
	overrideInt(lookup, "SAOPANEL_SELF_BACKUP_KEEP", &c.SelfBackup.Keep)
	overrideInt(lookup, "SAOPANEL_AUDIT_RETENTION_DAYS", &c.SelfBackup.AuditRetentionDays)
}

func dedupeDirs(dirs ...string) []string {
	clean := make([]string, 0, len(dirs))
	for _, d := range dirs {
		d = filepath.Clean(strings.TrimSpace(d))
		if d == "." || d == "" {
			continue
		}
		clean = append(clean, d)
	}
	// A nested root adds no coverage: walking the parent already reaches it.
	sort.Slice(clean, func(i, j int) bool { return len(clean[i]) < len(clean[j]) })
	out := make([]string, 0, len(clean))
	for _, d := range clean {
		if !withinAny(d, out) {
			out = append(out, d)
		}
	}
	return out
}

// NormalizeLogLifecycle validates and normalizes a policy coming from the API.
// The allowed roots are checked here so a bad path is a 422 before it reaches
// the filesystem; the manager re-checks after resolving symlinks at run time.
func NormalizeLogLifecycle(in LogLifecycleSettings, allowedRoots []string) (LogLifecycleSettings, error) {
	out := in
	out.Schedule = strings.ToLower(strings.TrimSpace(out.Schedule))
	if out.Schedule == "" {
		out.Schedule = "daily"
	}
	switch out.Schedule {
	case "hourly", "daily":
	default:
		return LogLifecycleSettings{}, fmt.Errorf("schedule must be hourly or daily")
	}
	if out.MaxSizeMB < 1 || out.MaxSizeMB > 1024 {
		return LogLifecycleSettings{}, fmt.Errorf("max_size_mb must be between 1 and 1024")
	}
	if out.MaxAgeDays < 1 || out.MaxAgeDays > 3650 {
		return LogLifecycleSettings{}, fmt.Errorf("max_age_days must be between 1 and 3650")
	}
	if out.KeepFiles < 1 || out.KeepFiles > 100 {
		return LogLifecycleSettings{}, fmt.Errorf("keep_files must be between 1 and 100")
	}
	if len(out.Dirs) == 0 {
		out.Dirs = dedupeDirs(allowedRoots...)
		if len(out.Dirs) == 0 {
			return LogLifecycleSettings{}, fmt.Errorf("dirs must not be empty")
		}
	}
	if len(out.Dirs) > 32 {
		return LogLifecycleSettings{}, fmt.Errorf("dirs must contain at most 32 entries")
	}
	clean := make([]string, 0, len(out.Dirs))
	seen := make(map[string]bool, len(out.Dirs))
	for _, raw := range out.Dirs {
		dir := filepath.Clean(strings.TrimSpace(raw))
		if dir == "." || dir == "" || !filepath.IsAbs(dir) {
			return LogLifecycleSettings{}, fmt.Errorf("dirs entries must be absolute paths: %q", raw)
		}
		if strings.ContainsAny(dir, "\x00\r\n") {
			return LogLifecycleSettings{}, fmt.Errorf("dirs entries must not contain control characters")
		}
		if !withinAny(dir, allowedRoots) {
			return LogLifecycleSettings{}, fmt.Errorf("dir %q is outside the panel's log roots", dir)
		}
		if !seen[dir] {
			seen[dir] = true
			clean = append(clean, dir)
		}
	}
	out.Dirs = dedupeDirs(clean...)
	return out, nil
}

func withinAny(dir string, roots []string) bool {
	dir = filepath.Clean(dir)
	for _, root := range roots {
		root = filepath.Clean(strings.TrimSpace(root))
		if root == "" {
			continue
		}
		if dir == root || strings.HasPrefix(dir, root+string(filepath.Separator)) {
			return true
		}
	}
	return false
}

// ValidateLogLifecycleBase is the startup check. It rejects a typo in
// panel.yaml instead of letting a bad schedule run forever unnoticed.
func ValidateLogLifecycleBase(lc LogLifecycle) error {
	if lc.Schedule != "" {
		switch strings.ToLower(strings.TrimSpace(lc.Schedule)) {
		case "hourly", "daily":
		default:
			return fmt.Errorf("log_lifecycle.schedule must be hourly or daily")
		}
	}
	for _, n := range []struct {
		name string
		v    int
		max  int
	}{
		{"max_size_mb", lc.MaxSizeMB, 1024},
		{"max_age_days", lc.MaxAgeDays, 3650},
		{"keep_files", lc.KeepFiles, 100},
	} {
		if n.v < 0 || n.v > n.max {
			return fmt.Errorf("log_lifecycle.%s must be between 0 and %d", n.name, n.max)
		}
	}
	for _, raw := range lc.Dirs {
		dir := strings.TrimSpace(raw)
		if dir == "" || !filepath.IsAbs(dir) {
			return fmt.Errorf("log_lifecycle.dirs entries must be absolute paths: %q", raw)
		}
	}
	return nil
}

// ValidateSelfBackupBase rejects an invalid clock before the scheduler is
// constructed; a backup that never runs because "03:10" was a typo is worse
// than a startup error.
func ValidateSelfBackupBase(sb SelfBackup) error {
	if sb.Keep < 0 || sb.Keep > 100 {
		return fmt.Errorf("self_backup.keep must be between 0 and 100")
	}
	if sb.AuditRetentionDays < 0 || sb.AuditRetentionDays > 3650 {
		return fmt.Errorf("self_backup.audit_retention_days must be between 0 and 3650")
	}
	if sb.At != "" {
		if _, _, err := ParseClock(sb.At); err != nil {
			return fmt.Errorf("self_backup.at: %w", err)
		}
	}
	if sb.Dir != "" && !filepath.IsAbs(sb.Dir) {
		return fmt.Errorf("self_backup.dir must be an absolute path")
	}
	return nil
}

// ParseClock parses the backup clock as HH:MM (24-hour).
func ParseClock(v string) (hour, minute int, err error) {
	v = strings.TrimSpace(v)
	left, right, ok := strings.Cut(v, ":")
	if !ok {
		return 0, 0, fmt.Errorf("clock must be HH:MM")
	}
	hour, err = strconv.Atoi(strings.TrimSpace(left))
	if err != nil {
		return 0, 0, fmt.Errorf("clock must be HH:MM")
	}
	minute, err = strconv.Atoi(strings.TrimSpace(right))
	if err != nil {
		return 0, 0, fmt.Errorf("clock must be HH:MM")
	}
	if hour < 0 || hour > 23 || minute < 0 || minute > 59 {
		return 0, 0, fmt.Errorf("clock must be between 00:00 and 23:59")
	}
	return hour, minute, nil
}

// SaveLogLifecycle persists the policy with the same node-preserving edit the
// other panel.yaml writers use: comments and unrelated keys survive.
func SaveLogLifecycle(path string, in LogLifecycleSettings) error {
	raw, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	var doc yaml.Node
	if len(raw) > 0 {
		if err := yaml.Unmarshal(raw, &doc); err != nil {
			return fmt.Errorf("parse %s: %w", path, err)
		}
	}
	if doc.Kind == 0 {
		doc.Kind = yaml.DocumentNode
		doc.Content = []*yaml.Node{{Kind: yaml.MappingNode, Tag: "!!map"}}
	}
	if doc.Kind != yaml.DocumentNode || len(doc.Content) == 0 {
		return fmt.Errorf("%s: unexpected YAML document shape", path)
	}
	root := doc.Content[0]
	if root.Kind != yaml.MappingNode {
		return fmt.Errorf("%s: top level must be a mapping", path)
	}
	setNested(root, []string{"log_lifecycle", "enabled"}, boolNode(in.Enabled))
	setNested(root, []string{"log_lifecycle", "dirs"}, strListNode(in.Dirs))
	setNested(root, []string{"log_lifecycle", "max_size_mb"}, intNode(in.MaxSizeMB))
	setNested(root, []string{"log_lifecycle", "max_age_days"}, intNode(in.MaxAgeDays))
	setNested(root, []string{"log_lifecycle", "keep_files"}, intNode(in.KeepFiles))
	setNested(root, []string{"log_lifecycle", "compress"}, boolNode(in.Compress))
	setNested(root, []string{"log_lifecycle", "schedule"}, strNode(in.Schedule))
	return writeYAMLDocument(path, &doc)
}
