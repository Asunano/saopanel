package protocol

// CronTask is the non-shell payload of a scheduled task. A shell task carries
// only Command; every other type carries the fields it needs here, and the
// child executes them directly instead of guessing from an argv.
//
// The struct is flat on purpose: it is both the stored params object the panel
// edits and the wire payload the agent receives, so a field cannot exist on one
// side and not the other.
type CronTask struct {
	Type string `json:"type"`

	// backup: archive one directory into a destination and keep N archives.
	Source string `json:"source,omitempty"`
	Dest   string `json:"dest,omitempty"`
	Keep   int    `json:"keep,omitempty"`
	Prefix string `json:"prefix,omitempty"`

	// url: one HTTP check. Timeout comes from the task's timeout_sec.
	URL            string            `json:"url,omitempty"`
	Method         string            `json:"method,omitempty"`
	Headers        map[string]string `json:"headers,omitempty"`
	Body           string            `json:"body,omitempty"`
	ExpectStatus   int               `json:"expect_status,omitempty"`
	ExpectContains string            `json:"expect_contains,omitempty"`
	AllowPrivate   bool              `json:"allow_private,omitempty"`

	// log: delete files older than N days under one allowed directory.
	Path          string `json:"path,omitempty"`
	Pattern       string `json:"pattern,omitempty"`
	OlderThanDays int    `json:"older_than_days,omitempty"`
	Recursive     bool   `json:"recursive,omitempty"`
	DryRun        bool   `json:"dry_run,omitempty"`

	// LogRoots is filled by the panel at submit time, never by the browser: the
	// agent re-checks the target path against the roots the panel owns.
	LogRoots []string `json:"log_roots,omitempty"`
}
