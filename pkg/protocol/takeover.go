package protocol

// Fixed takeover tool names. The panel may only ask for these two operations;
// neither accepts a shell, argv, binary path or arbitrary configuration path.
const (
	RuntimeDetectTool = "runtime.detect"
	NginxAdoptTool    = "nginx.adopt"
)

// Takeover error codes cross the panel/agent link and become the HTTP error
// code unchanged.
const (
	CodeTakeoverAdminRequired    = "takeover_admin_required"
	CodeTakeoverAgentUnavailable = "takeover_agent_unavailable"
	CodeTakeoverRequestInvalid   = "takeover_request_invalid"
	CodeTakeoverPlanInvalid      = "takeover_plan_invalid"
	CodeTakeoverConfirmInvalid   = "takeover_confirm_invalid"
	CodeTakeoverNotRoot          = "takeover_not_root"
	CodeTakeoverUnsupportedOS    = "takeover_unsupported_os"
	CodeTakeoverUnavailable      = "takeover_unavailable"
	CodeRuntimeDetectFailed      = "runtime_detect_failed"
	CodeSystemdUnavailable       = "systemd_unavailable"
	CodeNginxUnavailable         = "nginx_unavailable"
	CodeNginxAlreadyManaged      = "nginx_already_managed"
	CodeNginxConfUnavailable     = "nginx_conf_unavailable"
	CodeNginxConfigInvalid       = "nginx_config_invalid"
	CodeNginxIncludeConflict     = "nginx_include_conflict"
	CodeNginxTestFailed          = "nginx_test_failed"
	CodeNginxReloadFailed        = "nginx_reload_failed"
	CodeNginxRollbackFailed      = "nginx_rollback_failed"
	CodeNginxBusy                = "nginx_busy"
)

// RuntimeUnit is one fixed unit candidate's systemd state.
type RuntimeUnit struct {
	Name         string `json:"name"`
	LoadState    string `json:"load_state,omitempty"`
	ActiveState  string `json:"active_state,omitempty"`
	FragmentPath string `json:"fragment_path,omitempty"`
}

// RuntimeConfigPath is one known config directory and whether it exists.
type RuntimeConfigPath struct {
	Path   string `json:"path"`
	Exists bool   `json:"exists"`
}

// RuntimeStatus is one host runtime probe result.
type RuntimeStatus struct {
	Name           string              `json:"name"`
	Available      bool                `json:"available"`
	Binary         string              `json:"binary,omitempty"`
	Version        string              `json:"version,omitempty"`
	VersionCode    string              `json:"version_code,omitempty"`
	ManagedByPanel bool                `json:"managed_by_panel"`
	Units          []RuntimeUnit       `json:"units,omitempty"`
	ConfigPaths    []RuntimeConfigPath `json:"config_paths,omitempty"`
}

// RuntimeDetectResult is the stable runtime.detect answer.
type RuntimeDetectResult struct {
	Systemd     bool            `json:"systemd"`
	SystemdCode string          `json:"systemd_code,omitempty"`
	Runtimes    []RuntimeStatus `json:"runtimes"`
}

// NginxAdoptRequest is the closed request for nginx.adopt.
type NginxAdoptRequest struct {
	DryRun    bool   `json:"dry_run,omitempty"`
	PlanToken string `json:"plan_token,omitempty"`
	Confirm   string `json:"confirm,omitempty"`
}

// NginxAdoptResult is both the dry-run plan and the apply status. Password or
// arbitrary command data never appears here.
type NginxAdoptResult struct {
	Hostname       string   `json:"hostname"`
	State          string   `json:"state"` // adopted | pending | failed | unavailable
	NginxBin       string   `json:"nginx_bin,omitempty"`
	NginxVersion   string   `json:"nginx_version,omitempty"`
	ConfPath       string   `json:"conf_path,omitempty"`
	IncludePath    string   `json:"include_path,omitempty"`
	SymlinkPath    string   `json:"symlink_path,omitempty"`
	SymlinkTarget  string   `json:"symlink_target,omitempty"`
	SymlinkOK      bool     `json:"symlink_ok"`
	BodyOK         bool     `json:"body_ok"`
	HostInclude    bool     `json:"host_include"`
	ManagedByPanel bool     `json:"managed_by_panel"`
	Changed        bool     `json:"changed"`
	PlanToken      string   `json:"plan_token,omitempty"`
	BackupTarget   string   `json:"backup_target,omitempty"`
	Diff           string   `json:"diff,omitempty"`
	Steps          []string `json:"steps,omitempty"`
	Warnings       []string `json:"warnings,omitempty"`
	Applied        bool     `json:"applied"`
	Reloaded       bool     `json:"reloaded"`
	RolledBack     bool     `json:"rolled_back"`
	TestOutput     string   `json:"test_output,omitempty"`
	ReloadOutput   string   `json:"reload_output,omitempty"`
}
