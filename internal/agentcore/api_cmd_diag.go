package agentcore

// POST /v1/cmd/diag: one fixed read-only diagnostic command. The request
// names a command id and optional validated parameters; options, binary paths
// and shell syntax never come from the caller.

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"unicode"
)

type cmdDiagRequest struct {
	Command string `json:"command"`
	Unit    string `json:"unit"`
	Lines   *int   `json:"lines"`
	Mount   string `json:"mount"`
	Top     *int   `json:"top"`
}

type cmdDiagPlan struct {
	command  string
	binaries []string
	args     []string
	psTop    int
	unit     string
}

func (s *APIServer) handleCmdDiag(w http.ResponseWriter, r *http.Request, rid string) {
	var req cmdDiagRequest
	if !decodeStrictBody(w, r, rid, cmdBodyMaxBytes, &req) {
		return
	}
	plan, msg := planCmdDiag(req)
	if msg != "" {
		writeAPIError(w, http.StatusUnprocessableEntity, codeArgsInvalid, msg, rid)
		return
	}
	bin, ok := findFixedBinary(plan.binaries...)
	if !ok {
		writeAPIError(w, http.StatusServiceUnavailable, codeCmdUnavailable,
			"the "+plan.command+" binary is not installed on this node", rid)
		return
	}
	argv := append([]string{bin}, plan.args...)
	ctx, cancel := context.WithTimeout(r.Context(), cmdDiagTimeout)
	defer cancel()
	out := runFixedArgv(ctx, argv, cmdMaxOutput, cmdMaxOutput)
	res := cmdDiagResult(plan, out)
	extra := map[string]any{"exit_code": res.ExitCode, "ok": res.OK, "elapsed_ms": res.ElapsedMS}
	if plan.unit != "" {
		extra["unit"] = plan.unit
	}
	s.emitActionAudit(r, "cmd.diag", "cmd.diag", plan.command, extra)
	writeAPIJSON(w, http.StatusOK, envelopeData(res, rid))
}

func cmdDiagResult(plan cmdDiagPlan, out fixedExecResult) CmdDiagResult {
	stdout, stderr, trunc := clampCombinedOutput(out.stdout, out.stderr,
		out.stdoutTrunc, out.stderrTrunc, cmdMaxOutput)
	res := CmdDiagResult{
		Command: plan.command, OK: out.exitCode == 0 && !out.timedOut && !out.startErr,
		ExitCode: out.exitCode, Stdout: stdout, Stderr: stderr,
		Truncated: trunc, ElapsedMS: out.elapsedMS,
	}
	switch {
	case out.timedOut:
		res.ExitCode, res.OK, res.Error = -1, false, "command timed out"
	case out.startErr && out.err != nil:
		res.ExitCode, res.OK, res.Error = -1, false, out.err.Error()
	}
	if plan.psTop > 0 && res.Error == "" {
		limited, cut := limitPSTop(res.Stdout, plan.psTop)
		res.Stdout = limited
		res.Truncated = res.Truncated || cut
	}
	return res
}

func planCmdDiag(req cmdDiagRequest) (cmdDiagPlan, string) {
	lines, top, msg := validateCmdDiagOptional(req)
	if msg != "" {
		return cmdDiagPlan{}, msg
	}
	if msg := checkCmdDiagExtra(req); msg != "" {
		return cmdDiagPlan{}, msg
	}
	plan := cmdDiagPlan{command: req.Command, unit: req.Unit}
	switch req.Command {
	case "uptime":
		plan.binaries = []string{"/usr/bin/uptime", "/bin/uptime"}
	case "uname":
		plan.binaries = []string{"/usr/bin/uname", "/bin/uname"}
		plan.args = []string{"-a"}
	case "df":
		plan.binaries = []string{"/usr/bin/df", "/bin/df"}
		plan.args = []string{"-h"}
		if req.Mount != "" {
			plan.args = append(plan.args, "--", req.Mount)
		}
	case "free":
		plan.binaries = []string{"/usr/bin/free", "/bin/free"}
		plan.args = []string{"-m"}
	case "ip_addr":
		plan.binaries = []string{"/usr/sbin/ip", "/sbin/ip", "/usr/bin/ip", "/bin/ip"}
		plan.args = []string{"-j", "addr"}
	case "ip_route":
		plan.binaries = []string{"/usr/sbin/ip", "/sbin/ip", "/usr/bin/ip", "/bin/ip"}
		plan.args = []string{"-j", "route"}
	case "ps_top":
		plan.binaries = []string{"/usr/bin/ps", "/bin/ps"}
		plan.args = []string{"-eo", "pid,ppid,user,%cpu,%mem,comm", "--sort=-%cpu"}
		plan.psTop = top
	case "systemctl_status":
		return planSystemctlDiag(plan, req.Unit)
	case "journalctl_unit":
		return planJournalctlDiag(plan, req.Unit, lines)
	default:
		return cmdDiagPlan{}, "unknown diagnostic command"
	}
	return plan, ""
}

func planSystemctlDiag(plan cmdDiagPlan, unit string) (cmdDiagPlan, string) {
	if unit == "" {
		return plan, "unit is required for systemctl_status"
	}
	if !validCmdUnit(unit) {
		return plan, "unit is not a valid systemd unit name"
	}
	plan.binaries = []string{"/usr/bin/systemctl", "/bin/systemctl"}
	plan.args = []string{"status", "--no-pager", "--full", unit}
	return plan, ""
}

func planJournalctlDiag(plan cmdDiagPlan, unit string, lines int) (cmdDiagPlan, string) {
	if unit == "" {
		return plan, "unit is required for journalctl_unit"
	}
	if !validCmdUnit(unit) {
		return plan, "unit is not a valid systemd unit name"
	}
	plan.binaries = []string{"/usr/bin/journalctl", "/bin/journalctl"}
	plan.args = []string{"-u", unit, "-n", strconv.Itoa(lines), "--no-pager"}
	return plan, ""
}

func checkCmdDiagExtra(req cmdDiagRequest) string {
	switch req.Command {
	case "df":
		if req.Unit != "" || req.Lines != nil || req.Top != nil {
			return "df accepts only the optional mount parameter"
		}
	case "ps_top":
		if req.Unit != "" || req.Mount != "" || req.Lines != nil {
			return "ps_top accepts only the optional top parameter"
		}
	case "systemctl_status":
		if req.Mount != "" || req.Lines != nil || req.Top != nil {
			return "systemctl_status accepts only unit"
		}
	case "journalctl_unit":
		if req.Mount != "" || req.Top != nil {
			return "journalctl_unit accepts only unit and lines"
		}
	case "uptime", "uname", "free", "ip_addr", "ip_route":
		if req.Unit != "" || req.Mount != "" || req.Lines != nil || req.Top != nil {
			return "this diagnostic command takes no parameters"
		}
	}
	return ""
}

func validateCmdDiagOptional(req cmdDiagRequest) (int, int, string) {
	lines := cmdDiagLinesDefault
	if req.Lines != nil {
		if *req.Lines < 1 || *req.Lines > cmdDiagLinesMax {
			return 0, 0, "lines must be between 1 and 500"
		}
		lines = *req.Lines
	}
	top := cmdDiagTopDefault
	if req.Top != nil {
		if *req.Top < 1 || *req.Top > cmdDiagTopMax {
			return 0, 0, "top must be between 1 and 50"
		}
		top = *req.Top
	}
	if req.Mount != "" && !validCmdMount(req.Mount) {
		return 0, 0, "mount must be an absolute path without whitespace, NUL or .."
	}
	if req.Unit != "" && !validCmdUnit(req.Unit) {
		return 0, 0, "unit is not a valid systemd unit name"
	}
	return lines, top, ""
}

func validCmdUnit(unit string) bool {
	if unit == "" || len(unit) > cmdDiagUnitMax || unit[0] == '-' {
		return false
	}
	for i := 0; i < len(unit); i++ {
		c := unit[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9':
		case c == '_', c == '.', c == '@', c == '-':
		default:
			return false
		}
	}
	return true
}

func validCmdMount(mount string) bool {
	if mount == "" || len(mount) > cmdDiagMountMaxBytes || !strings.HasPrefix(mount, "/") {
		return false
	}
	if strings.Contains(mount, "..") {
		return false
	}
	for _, r := range mount {
		if r == 0 || unicode.IsSpace(r) || unicode.IsControl(r) {
			return false
		}
	}
	return true
}
