package firewallrules

// P13 system takeover. A management-backend switch only changes where the panel
// writes; a takeover changes which firewall the host itself runs: it snapshots
// every involved backend, migrates the panel's marked rules into an explicitly
// chosen target, persists them, disables the currently active backends, enables
// the target and verifies the result, rolling back on the first failure.
//
// The target is never inferred. The request names exactly one of the five
// backends, and a host with several active backends can only be taken over after
// the operator repeats "TAKE OVER <target>".

import (
	"strings"
	"time"

	"saopanel/internal/firewallinventory"
)

const (
	// TakeoverConfirm is the typed phrase prefix. The full phrase names the
	// target: "TAKE OVER ufw".
	TakeoverConfirm = "TAKE OVER "

	// CodeTargetRequired is the 422 answer when a takeover request has no
	// explicit target, including a host whose detection is a conflict.
	CodeTargetRequired = "firewall_target_required"
	// CodeSnapshotFailed means at least one involved backend could not be
	// snapshotted; no host change was made.
	CodeSnapshotFailed = "firewall_snapshot_failed"
	// CodeTakeoverFailed is a host change that failed and was rolled back (or
	// could only be rolled back partially; the message says which).
	CodeTakeoverFailed = "firewall_takeover_failed"
)

// takeoverTargets is the closed target set. ip6tables is a target of its own:
// taking over only the IPv6 ruleset is a valid, narrower choice.
var takeoverTargets = []string{
	"ufw", "iptables", "ip6tables", "firewalld", "nftables",
}

// TakeoverTargets returns a copy of the closed target list.
func TakeoverTargets() []string { return append([]string{}, takeoverTargets...) }

// ValidTakeoverTarget reports whether target is one of the five backends.
func ValidTakeoverTarget(target string) bool {
	for _, name := range takeoverTargets {
		if name == target {
			return true
		}
	}
	return false
}

// TakeoverPhrase is the exact typed confirm for one target.
func TakeoverPhrase(target string) string {
	return TakeoverConfirm + strings.ToLower(strings.TrimSpace(target))
}

// TakeoverRequest is the closed body of takeover preview and apply. Preview
// ignores Confirm; apply requires it to equal TakeoverPhrase(Target).
type TakeoverRequest struct {
	Target     string `json:"target"`
	Confirm    string `json:"confirm,omitempty"`
	IncludeAll bool   `json:"include_all,omitempty"`
	GuardPorts []int  `json:"guard_ports,omitempty"`
}

// TakeoverCurrent is the detection verdict a takeover starts from.
type TakeoverCurrent struct {
	Mode           string                       `json:"mode"`
	Selected       string                       `json:"selected_backend,omitempty"`
	Suggested      string                       `json:"suggested_backend,omitempty"`
	ConfiguredMode string                       `json:"configured_mode"`
	Conflict       bool                         `json:"conflict"`
	Active         []string                     `json:"active_backends"`
	Conflicts      []firewallinventory.Conflict `json:"conflicts"`
}

// TakeoverSnapshot is one involved backend's captured state. Preview reports
// the size without writing a file; apply fills Path after saving.
type TakeoverSnapshot struct {
	Backend string `json:"backend"`
	Kind    string `json:"kind"`
	Bytes   int    `json:"bytes"`
	Path    string `json:"path,omitempty"`
	OK      bool   `json:"ok"`
	Detail  string `json:"detail,omitempty"`
}

// TakeoverGroup is one marker group's migration outcome. Unmanaged rows are
// listed only when include_all asked for them and get a stable generated marker.
type TakeoverGroup struct {
	Marker    string   `json:"marker"`
	GroupID   string   `json:"group_id,omitempty"`
	Source    string   `json:"source"`
	Backend   string   `json:"backend"`
	Family    string   `json:"family"`
	Direction string   `json:"direction"`
	Action    string   `json:"action"`
	Protocol  string   `json:"protocol"`
	Ports     string   `json:"ports,omitempty"`
	Sources   []string `json:"sources"`
	Note      string   `json:"note,omitempty"`
	Count     int      `json:"count"`
	Unmanaged bool     `json:"unmanaged"`
	Outcome   string   `json:"outcome"`
	Reason    string   `json:"reason,omitempty"`
}

// TakeoverForward is one DNAT row this build will not migrate. It is listed,
// never silently dropped.
type TakeoverForward struct {
	Marker  string `json:"marker,omitempty"`
	Backend string `json:"backend"`
	Family  string `json:"family"`
	Public  string `json:"public_port,omitempty"`
	Managed bool   `json:"managed"`
	Reason  string `json:"reason"`
}

// TakeoverSummary is the preview/apply count set.
type TakeoverSummary struct {
	Groups              int `json:"groups"`
	Migrate             int `json:"migrate"`
	SkipExists          int `json:"skip_exists"`
	Unsupported         int `json:"unsupported"`
	Invalid             int `json:"invalid"`
	Rules               int `json:"rules"`
	Unmanaged           int `json:"unmanaged"`
	ForwardsUnsupported int `json:"forwards_unsupported"`
}

// TakeoverGuard is the SSH/panel reachability check for the target. OK=false
// means apply refuses before the first write.
type TakeoverGuard struct {
	Ports   []int  `json:"ports"`
	OK      bool   `json:"ok"`
	Missing []int  `json:"missing"`
	Source  string `json:"source,omitempty"`
	Detail  string `json:"detail,omitempty"`
}

// TakeoverPreviewResult answers POST /v1/firewall/takeover/preview.
type TakeoverPreviewResult struct {
	SchemaVersion      int                          `json:"schema_version"`
	GeneratedAt        time.Time                    `json:"generated_at"`
	Target             string                       `json:"target,omitempty"`
	Supported          bool                         `json:"supported"`
	Valid              bool                         `json:"valid"`
	Current            TakeoverCurrent              `json:"current"`
	SourceBackends     []string                     `json:"source_backends"`
	TargetBackend      string                       `json:"target_backend,omitempty"`
	TargetActive       bool                         `json:"target_active"`
	Conflicts          []firewallinventory.Conflict `json:"conflicts"`
	Snapshots          []TakeoverSnapshot           `json:"snapshots"`
	SnapshotTotalBytes int                          `json:"snapshot_total_bytes"`
	Groups             []TakeoverGroup              `json:"groups"`
	Forwards           []TakeoverForward            `json:"forwards"`
	Summary            TakeoverSummary              `json:"summary"`
	Guard              TakeoverGuard                `json:"guard"`
	Persistence        string                       `json:"persistence,omitempty"`
	Blockers           []string                     `json:"blockers"`
	Warnings           []string                     `json:"warnings"`
}

// TakeoverStep is one host action of an apply or rollback.
type TakeoverStep struct {
	Step    string `json:"step"`
	Backend string `json:"backend,omitempty"`
	OK      bool   `json:"ok"`
	Detail  string `json:"detail,omitempty"`
}

// TakeoverRollback is the honest inverse outcome. Partial=true means at least
// one inverse step failed or cannot be expressed, and Detail names it.
type TakeoverRollback struct {
	Attempted bool           `json:"attempted"`
	OK        bool           `json:"ok"`
	Partial   bool           `json:"partial"`
	Steps     []TakeoverStep `json:"steps"`
	Detail    string         `json:"detail,omitempty"`
}

// TakeoverResult answers POST /v1/firewall/takeover after the host changed.
type TakeoverResult struct {
	SchemaVersion      int                `json:"schema_version"`
	Target             string             `json:"target"`
	PreviousMode       string             `json:"previous_mode"`
	Mode               string             `json:"mode"`
	Changed            bool               `json:"changed"`
	Current            TakeoverCurrent    `json:"current"`
	Snapshots          []TakeoverSnapshot `json:"snapshots"`
	SnapshotTotalBytes int                `json:"snapshot_total_bytes"`
	Summary            TakeoverSummary    `json:"summary"`
	Created            []string           `json:"created"`
	Skipped            int                `json:"skipped"`
	Persist            PersistResult      `json:"persist"`
	Steps              []TakeoverStep     `json:"steps"`
	Rollback           TakeoverRollback   `json:"rollback"`
	Warnings           []string           `json:"warnings"`
}
