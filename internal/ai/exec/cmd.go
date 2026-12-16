package exec

// P2 WS-D5: controlled command execution. cmd.diag runs one fixed read-only
// diagnostic command from the agent's table; cmd.run executes one binary whose
// exact absolute path is listed in the panel's ai.exec.allow whitelist. Neither
// tool ever builds a shell string, and cmd.run is published only when the
// allowlist is non-empty and is marked NoGrant so a plan grant never covers it.

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode"

	"saopanel/pkg/tool"
)

const (
	cmdDiagPath = "/v1/cmd/diag"
	cmdRunPath  = "/v1/cmd/run"

	cmdDiagTimeout = 15 * time.Second
	cmdRunTimeout  = 20 * time.Second

	cmdDiagUnitMax      = 128
	cmdDiagLinesDefault = 100
	cmdDiagLinesMax     = 500
	cmdDiagTopDefault   = 15
	cmdDiagTopMax       = 50
	cmdDiagMountMax     = 1024

	cmdRunMaxArgs     = 32
	cmdRunMaxArgBytes = 1024
)

var cmdDiagUnitPattern = regexp.MustCompile(`^[A-Za-z0-9_.@-]+$`)

var cmdDiagCommands = []string{
	"uptime", "uname", "df", "free", "ip_addr", "ip_route",
	"ps_top", "systemctl_status", "journalctl_unit",
}

type cmdDiagArgs struct {
	Command string `json:"command"`
	Unit    string `json:"unit,omitempty"`
	Lines   *int   `json:"lines,omitempty"`
	Mount   string `json:"mount,omitempty"`
	Top     *int   `json:"top,omitempty"`
}

type cmdRunArgs struct {
	Command string   `json:"command"`
	Args    []string `json:"args,omitempty"`
}

const cmdDiagSchema = `{"type":"object","required":["command"],"properties":{
	"command":{"type":"string","enum":["uptime","uname","df","free","ip_addr","ip_route","ps_top","systemctl_status","journalctl_unit"],"description":"固定诊断命令 id"},
	"unit":{"type":"string","description":"systemd 单元名，仅 systemctl_status/journalctl_unit 使用，匹配 ^[A-Za-z0-9_.@-]+$ 且不超过 128 字节"},
	"lines":{"type":"integer","minimum":1,"maximum":500,"description":"仅 journalctl_unit 使用，默认 100"},
	"mount":{"type":"string","description":"仅 df 使用的挂载点绝对路径，不含空白、控制字符或 .."},
	"top":{"type":"integer","minimum":1,"maximum":50,"description":"仅 ps_top 使用，默认 15"}}}`

func (r *Runner) cmdTools() []tool.Tool {
	out := []tool.Tool{r.cmdDiagTool()}
	if len(r.allow) > 0 {
		out = append(out, r.cmdRunTool())
	}
	return out
}

func (r *Runner) cmdDiagTool() tool.Tool {
	return tool.Tool{
		Name: "cmd.diag", Title: "固定只读诊断命令", Risk: tool.RiskRead,
		Idempotent: true, Timeout: cmdDiagTimeout,
		Desc: "运行固定只读诊断命令（POST /v1/cmd/diag），支持 uptime/uname/df/free/" +
			"ip_addr/ip_route/ps_top/systemctl_status/journalctl_unit；无 shell、无自定义选项。",
		Schema: json.RawMessage(cmdDiagSchema),
		Call: r.run("cmd", "cmd.diag", func(ctx context.Context, raw json.RawMessage) (any, error) {
			body, err := cmdDiagBody(raw)
			if err != nil {
				return nil, err
			}
			out, err := r.call(ctx, "POST", cmdDiagPath, body, nil, cmdDiagTimeout)
			if err != nil {
				return nil, err
			}
			return dataObject(out), nil
		}),
	}
}

func cmdDiagBody(raw json.RawMessage) (map[string]any, error) {
	var a cmdDiagArgs
	if err := decodeArgs(raw, &a); err != nil {
		return nil, argsErr(err)
	}
	if !validCmdDiagCommand(a.Command) {
		return nil, fmt.Errorf("args_invalid: command must be one of %s", strings.Join(cmdDiagCommands, ", "))
	}
	body := map[string]any{"command": a.Command}
	if err := cmdDiagParams(a, body); err != nil {
		return nil, err
	}
	return body, nil
}

func validCmdDiagCommand(command string) bool {
	for _, name := range cmdDiagCommands {
		if command == name {
			return true
		}
	}
	return false
}

func cmdDiagParams(a cmdDiagArgs, body map[string]any) error {
	switch a.Command {
	case "df":
		return cmdDiagDF(a, body)
	case "ps_top":
		return cmdDiagTop(a, body)
	case "systemctl_status":
		return cmdDiagSystemctl(a, body)
	case "journalctl_unit":
		return cmdDiagJournalctl(a, body)
	default:
		if a.Unit != "" || a.Mount != "" || a.Lines != nil || a.Top != nil {
			return fmt.Errorf("args_invalid: this diagnostic command takes no parameters")
		}
		return nil
	}
}

func cmdDiagDF(a cmdDiagArgs, body map[string]any) error {
	if a.Unit != "" || a.Lines != nil || a.Top != nil {
		return fmt.Errorf("args_invalid: df accepts only the optional mount parameter")
	}
	if a.Mount == "" {
		return nil
	}
	mount, err := cmdDiagMountArg(a.Mount)
	if err != nil {
		return err
	}
	body["mount"] = mount
	return nil
}

func cmdDiagTop(a cmdDiagArgs, body map[string]any) error {
	if a.Unit != "" || a.Mount != "" || a.Lines != nil {
		return fmt.Errorf("args_invalid: ps_top accepts only the optional top parameter")
	}
	top := cmdDiagTopDefault
	if a.Top != nil {
		if *a.Top < 1 || *a.Top > cmdDiagTopMax {
			return fmt.Errorf("args_invalid: top must be between 1 and %d", cmdDiagTopMax)
		}
		top = *a.Top
	}
	body["top"] = top
	return nil
}

func cmdDiagSystemctl(a cmdDiagArgs, body map[string]any) error {
	if a.Mount != "" || a.Lines != nil || a.Top != nil {
		return fmt.Errorf("args_invalid: systemctl_status accepts only unit")
	}
	unit, err := cmdDiagUnitArg(a.Unit)
	if err != nil {
		return err
	}
	body["unit"] = unit
	return nil
}

func cmdDiagJournalctl(a cmdDiagArgs, body map[string]any) error {
	if a.Mount != "" || a.Top != nil {
		return fmt.Errorf("args_invalid: journalctl_unit accepts only unit and lines")
	}
	unit, err := cmdDiagUnitArg(a.Unit)
	if err != nil {
		return err
	}
	lines := cmdDiagLinesDefault
	if a.Lines != nil {
		if *a.Lines < 1 || *a.Lines > cmdDiagLinesMax {
			return fmt.Errorf("args_invalid: lines must be between 1 and %d", cmdDiagLinesMax)
		}
		lines = *a.Lines
	}
	body["unit"] = unit
	body["lines"] = lines
	return nil
}

func cmdDiagUnitArg(v string) (string, error) {
	if v == "" {
		return "", fmt.Errorf("args_invalid: unit is required for this diagnostic command")
	}
	if len(v) > cmdDiagUnitMax || strings.HasPrefix(v, "-") || v == "." || v == ".." ||
		!cmdDiagUnitPattern.MatchString(v) {
		return "", fmt.Errorf("args_invalid: unit must match ^[A-Za-z0-9_.@-]+$ and be at most %d bytes", cmdDiagUnitMax)
	}
	return v, nil
}

func cmdDiagMountArg(v string) (string, error) {
	msg := "args_invalid: mount must be an absolute path without whitespace, control characters or .."
	if len(v) > cmdDiagMountMax || !strings.HasPrefix(v, "/") || strings.Contains(v, "..") {
		return "", fmt.Errorf("%s", msg)
	}
	for _, r := range v {
		if r == 0 || unicode.IsSpace(r) || unicode.IsControl(r) {
			return "", fmt.Errorf("%s", msg)
		}
	}
	return v, nil
}

func (r *Runner) cmdRunTool() tool.Tool {
	allowText := strings.Join(r.allow, ", ")
	return tool.Tool{
		Name: "cmd.run", Title: "执行白名单命令", Risk: tool.RiskWrite,
		NoGrant: true, Timeout: cmdRunTimeout,
		Desc:   "执行 ai.exec.allow 白名单中的二进制（POST /v1/cmd/run），参数为 argv 数组且不经过 shell；只允许以下命令：" + allowText,
		Schema: cmdRunSchema(r.allow),
		Call:   r.run("cmd", "cmd.run", r.cmdRunCall),
	}
}

func cmdRunSchema(allow []string) json.RawMessage {
	commandDesc := "必须是 ai.exec.allow 中的绝对路径，严格匹配；当前只允许以下命令：" + strings.Join(allow, ", ")
	schema := map[string]any{
		"type":     "object",
		"required": []string{"command"},
		"properties": map[string]any{
			"command": map[string]any{"type": "string", "description": commandDesc},
			"args": map[string]any{
				"type": "array", "maxItems": cmdRunMaxArgs,
				"items":       map[string]any{"type": "string"},
				"description": "argv 参数数组，最多 32 项、每项最多 1024 字节、不含 NUL；不经过 shell",
			},
		},
	}
	raw, err := json.Marshal(schema)
	if err != nil {
		return json.RawMessage(`{"type":"object"}`)
	}
	return raw
}

func (r *Runner) cmdRunCall(ctx context.Context, raw json.RawMessage) (any, error) {
	var a cmdRunArgs
	if err := decodeArgs(raw, &a); err != nil {
		return nil, argsErr(err)
	}
	if a.Command == "" {
		return nil, fmt.Errorf("args_invalid: command is required")
	}
	if !r.cmdAllowed(a.Command) {
		return nil, fmt.Errorf("args_invalid: command is not in ai.exec.allow")
	}
	args, err := validateCmdRunArgs(a.Args)
	if err != nil {
		return nil, err
	}
	body := map[string]any{"command": a.Command, "args": args}
	out, err := r.call(ctx, "POST", cmdRunPath, body, approval("cmd.run", "write"), cmdRunTimeout)
	if err != nil {
		return nil, err
	}
	return dataObject(out), nil
}

func (r *Runner) cmdAllowed(command string) bool {
	for _, allowed := range r.allow {
		if command == allowed {
			return true
		}
	}
	return false
}

func validateCmdRunArgs(in []string) ([]string, error) {
	if len(in) > cmdRunMaxArgs {
		return nil, fmt.Errorf("args_invalid: args has more than %d items", cmdRunMaxArgs)
	}
	out := make([]string, len(in))
	for i, arg := range in {
		if len(arg) > cmdRunMaxArgBytes {
			return nil, fmt.Errorf("args_invalid: an arg is longer than %d bytes", cmdRunMaxArgBytes)
		}
		if strings.ContainsRune(arg, 0) {
			return nil, fmt.Errorf("args_invalid: an arg contains NUL")
		}
		out[i] = arg
	}
	return out, nil
}
