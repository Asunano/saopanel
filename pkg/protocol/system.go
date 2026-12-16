package protocol

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"
)

// Fixed agent tool names. The panel never sends a shell line, an argv or an
// arbitrary systemd unit template: each name selects one bounded operation.
const (
	SystemServicesTool    = "system.services"
	SystemServiceTool     = "system.service"
	SystemProcessesTool   = "system.processes"
	SystemProcessKillTool = "system.process_kill"
)

// Service actions accepted by system.service.
const (
	SystemServiceStart   = "start"
	SystemServiceStop    = "stop"
	SystemServiceRestart = "restart"
	SystemServiceReload  = "reload"
	SystemServiceEnable  = "enable"
	SystemServiceDisable = "disable"
)

// Stable error codes. They cross the panel/agent link and are returned by the
// HTTP layer, so a UI can explain the failure without parsing prose.
const (
	CodeSystemUnavailable  = "system_unavailable"
	CodeSystemdUnavailable = "systemd_unavailable"
	CodeSystemRequest      = "system_request_invalid"
	CodeUnitInvalid        = "system_unit_invalid"
	CodeUnitProtected      = "system_unit_protected"
	CodeUnitConfirm        = "system_unit_confirm_invalid"
	CodeServiceAction      = "system_service_action_invalid"
	CodeServiceFailed      = "system_service_failed"
	CodeProcessInvalid     = "system_process_invalid"
	CodeProcessNotFound    = "system_process_not_found"
	CodeProcessProtected   = "system_process_protected"
	CodeProcessConfirm     = "system_process_confirm_invalid"
	CodeSystemTimeout      = "system_timeout"
	CodeSystemError        = "system_error"
)

// SystemError is a coded failure. Code is the stable wire/HTTP code.
type SystemError struct {
	CodeName string
	Msg      string
}

func (e *SystemError) Error() string { return e.Msg }

// Code lets invoke discover the machine-readable code.
func (e *SystemError) Code() string { return e.CodeName }

// SystemCoded builds a coded error.
func SystemCoded(code, msg string) error { return &SystemError{CodeName: code, Msg: msg} }

// SystemCodeOf returns the code carried by err, or "".
func SystemCodeOf(err error) string {
	if e, ok := err.(*SystemError); ok {
		return e.CodeName
	}
	return ""
}

// SystemServicesRequest is the bounded list request. State accepts all,
// active, inactive, failed, enabled or disabled.
type SystemServicesRequest struct {
	Query string `json:"query,omitempty"`
	State string `json:"state,omitempty"`
	Limit int    `json:"limit,omitempty"`
}

// SystemService is one systemd unit row. Enabled is the unit-file state
// (enabled/disabled/static/masked) rather than a boolean, because static units
// can be active without being enabled.
type SystemService struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Load        string `json:"load"`
	Active      string `json:"active"`
	Sub         string `json:"sub"`
	Enabled     string `json:"enabled"`
}

// SystemServicesResult is server-side filtered and bounded.
type SystemServicesResult struct {
	Services  []SystemService `json:"services"`
	Count     int             `json:"count"`
	Total     int             `json:"total"`
	Truncated bool            `json:"truncated"`
	Systemd   bool            `json:"systemd"`
	State     string          `json:"state,omitempty"`
	Query     string          `json:"query,omitempty"`
}

// SystemServiceRequest is one lifecycle action.
type SystemServiceRequest struct {
	Unit    string `json:"unit"`
	Action  string `json:"action"`
	Confirm string `json:"confirm,omitempty"`
}

// SystemServiceResult reports the accepted action. The caller re-reads the
// list instead of trusting a synthetic state.
type SystemServiceResult struct {
	Unit   string `json:"unit"`
	Action string `json:"action"`
	OK     bool   `json:"ok"`
}

// SystemProcessesRequest controls the bounded /proc listing.
type SystemProcessesRequest struct {
	Query string `json:"query,omitempty"`
	Sort  string `json:"sort,omitempty"` // rss (default) or cpu
	Limit int    `json:"limit,omitempty"`
}

// SystemProcess is one /proc projection. It never includes environment
// variables or open file descriptors.
type SystemProcess struct {
	PID        int     `json:"pid"`
	PPID       int     `json:"ppid"`
	User       string  `json:"user"`
	State      string  `json:"state"`
	RSSKB      uint64  `json:"rss_kb"`
	CPU        float64 `json:"cpu_pct"`
	Cmdline    string  `json:"cmdline"`
	Kernel     bool    `json:"kernel_thread,omitempty"`
	Threads    int     `json:"threads,omitempty"`
	StartTicks uint64  `json:"start_ticks,omitempty"`
	Sampled    bool    `json:"sampled"`
	Warming    bool    `json:"warming_up,omitempty"`
}

// SystemProcessesResult is the bounded list. Total is measured before Limit.
type SystemProcessesResult struct {
	Processes []SystemProcess `json:"processes"`
	Count     int             `json:"count"`
	Total     int             `json:"total"`
	Truncated bool            `json:"truncated"`
	Sort      string          `json:"sort"`
	Query     string          `json:"query,omitempty"`
}

// SystemProcessKillRequest uses the PID as the typed confirmation.
type SystemProcessKillRequest struct {
	PID     int    `json:"pid"`
	Confirm string `json:"confirm"`
}

// SystemProcessKillResult reports whether the process was gone after SIGTERM.
type SystemProcessKillResult struct {
	PID        int    `json:"pid"`
	Signal     string `json:"signal"`
	Terminated bool   `json:"terminated"`
}

var unitPattern = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.@:-]*\.service$`)

// NormalizeServicesRequest validates the list request and fills defaults.
func NormalizeServicesRequest(req *SystemServicesRequest) error {
	if req == nil {
		return SystemCoded(CodeSystemRequest, "请求不能为空")
	}
	req.Query = strings.TrimSpace(req.Query)
	if len(req.Query) > 128 {
		return SystemCoded(CodeSystemRequest, "查询字符串不能超过 128 字符")
	}
	req.State = strings.ToLower(strings.TrimSpace(req.State))
	if req.State == "" {
		req.State = "all"
	}
	switch req.State {
	case "all", "active", "inactive", "failed", "enabled", "disabled":
	default:
		return SystemCoded(CodeSystemRequest, "状态筛选必须是 all/active/inactive/failed/enabled/disabled")
	}
	if req.Limit == 0 {
		req.Limit = 200
	}
	if req.Limit < 1 || req.Limit > 500 {
		return SystemCoded(CodeSystemRequest, "limit 必须在 1..500")
	}
	return nil
}

// NormalizeServiceRequest validates a unit action and returns a protection
// error before the agent executes anything. The agent repeats the checks.
func NormalizeServiceRequest(req *SystemServiceRequest) error {
	if req == nil {
		return SystemCoded(CodeSystemRequest, "请求不能为空")
	}
	unit := strings.TrimSpace(req.Unit)
	if unit != req.Unit {
		return SystemCoded(CodeUnitInvalid, "unit 名不能包含前后空白")
	}
	req.Unit = unit
	req.Action = strings.ToLower(strings.TrimSpace(req.Action))
	req.Confirm = strings.TrimSpace(req.Confirm)
	if !unitPattern.MatchString(req.Unit) || len(req.Unit) > 128 {
		return SystemCoded(CodeUnitInvalid, "只允许操作标准 .service 单元名")
	}
	switch req.Action {
	case SystemServiceStart, SystemServiceStop, SystemServiceRestart,
		SystemServiceReload, SystemServiceEnable, SystemServiceDisable:
	default:
		return SystemCoded(CodeServiceAction, "不支持的服务操作")
	}
	if unitIsPanel(req.Unit) {
		if req.Confirm != req.Unit {
			return SystemCoded(CodeUnitConfirm, "操作面板自身服务需要输入完整 unit 名确认")
		}
		return nil
	}
	if (req.Action == SystemServiceStop || req.Action == SystemServiceDisable) &&
		unitIsCritical(req.Unit) {
		return SystemCoded(CodeUnitProtected, "拒绝停止或禁用系统关键服务")
	}
	return nil
}

func unitIsPanel(unit string) bool {
	return strings.HasPrefix(unit, "saopanel") ||
		strings.HasSuffix(unit, "-saopanel.service")
}

func unitIsCritical(unit string) bool {
	if unit == "ssh.service" || unit == "sshd.service" || unit == "dbus.service" ||
		unit == "systemd-logind.service" || unit == "systemd-networkd.service" ||
		unit == "systemd-resolved.service" || unit == "networking.service" ||
		unit == "NetworkManager.service" {
		return true
	}
	return strings.HasPrefix(unit, "systemd-") || strings.HasPrefix(unit, "dbus-")
}

// NormalizeProcessesRequest validates the process listing.
func NormalizeProcessesRequest(req *SystemProcessesRequest) error {
	if req == nil {
		return SystemCoded(CodeSystemRequest, "请求不能为空")
	}
	req.Query = strings.TrimSpace(req.Query)
	if len(req.Query) > 128 {
		return SystemCoded(CodeSystemRequest, "查询字符串不能超过 128 字符")
	}
	req.Sort = strings.ToLower(strings.TrimSpace(req.Sort))
	if req.Sort == "" {
		req.Sort = "rss"
	}
	if req.Sort != "rss" && req.Sort != "cpu" && req.Sort != "pid" {
		return SystemCoded(CodeSystemRequest, "sort 必须是 rss/cpu/pid")
	}
	if req.Limit == 0 {
		req.Limit = 200
	}
	if req.Limit < 1 || req.Limit > 500 {
		return SystemCoded(CodeSystemRequest, "limit 必须在 1..500")
	}
	return nil
}

// NormalizeKillRequest enforces the typed confirmation, pid range and the
// never-kill set that can be checked without /proc.
func NormalizeKillRequest(req *SystemProcessKillRequest) error {
	if req == nil {
		return SystemCoded(CodeSystemRequest, "请求不能为空")
	}
	if req.PID <= 1 {
		return SystemCoded(CodeProcessProtected, "不能结束 PID 1 或无效 PID")
	}
	if strings.TrimSpace(req.Confirm) != fmt.Sprint(req.PID) {
		return SystemCoded(CodeProcessConfirm, "confirm 必须等于目标 PID")
	}
	return nil
}

// SortServices orders by unit name. It is exported for the agent and tests.
func SortServices(rows []SystemService) {
	sort.Slice(rows, func(i, j int) bool { return rows[i].Name < rows[j].Name })
}

// Duration returns the action timeout. It lives in the protocol package so the
// panel and agent enforce the same budget.
func SystemTimeout(tool string) time.Duration {
	switch tool {
	case SystemServiceTool:
		return 40 * time.Second
	case SystemProcessesTool:
		return 15 * time.Second
	case SystemProcessKillTool:
		return 10 * time.Second
	default:
		return 20 * time.Second
	}
}
