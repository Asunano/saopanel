package agentcore

// Controlled command execution (P2 WS-A): POST /v1/cmd/diag and
// POST /v1/cmd/run.
//
// diag is a read-shaped exempt route over a fixed command table: the caller
// chooses a command id and a few validated parameters, never options, a binary
// or a shell. run is an approved write route; the panel decides the binary
// allowlist and mints the cmd.run approval token, while the agent enforces the
// absolute-path/argv shape and executes directly with a minimal environment.

import (
	"net/http"
	"strings"
	"time"
)

const (
	apiPathCmdDiag = "/v1/cmd/diag"
	apiPathCmdRun  = "/v1/cmd/run"

	apiToolCmdRun = "cmd.run"

	codeCmdUnavailable = "cmd_unavailable"

	cmdBodyMaxBytes = 64 << 10
	cmdMaxOutput    = 32 << 10

	cmdDiagTimeout = 10 * time.Second
	cmdRunTimeout  = 15 * time.Second

	cmdRunMaxCommandBytes = 512
	cmdRunMaxArgs         = 32
	cmdRunMaxArgBytes     = 1024

	cmdDiagUnitMax       = 128
	cmdDiagLinesDefault  = 100
	cmdDiagLinesMax      = 500
	cmdDiagTopDefault    = 15
	cmdDiagTopMax        = 50
	cmdDiagMountMaxBytes = 1024
)

func init() {
	writeToolMethod[apiToolCmdRun] = http.MethodPost
}

// routeCmd dispatches /v1/cmd. Every path under the prefix is claimed so a
// malformed child cannot fall through to another surface.
func (s *APIServer) routeCmd(w http.ResponseWriter, r *http.Request, rid string) bool {
	switch {
	case r.URL.Path == apiPathCmdDiag:
		if !requirePOST(w, r, rid) {
			return true
		}
		s.handleCmdDiag(w, r, rid)
		return true
	case r.URL.Path == apiPathCmdRun:
		s.runWrite(w, r, apiToolCmdRun, rid, s.handleCmdRun)
		return true
	case r.URL.Path == "/v1/cmd" || strings.HasPrefix(r.URL.Path, "/v1/cmd/"):
		writeAPIError(w, http.StatusNotFound, "not_found", "no such endpoint", rid)
		return true
	default:
		return false
	}
}

// CmdDiagResult is the data of POST /v1/cmd/diag.
type CmdDiagResult struct {
	Command   string `json:"command"`
	OK        bool   `json:"ok"`
	ExitCode  int    `json:"exit_code"`
	Stdout    string `json:"stdout"`
	Stderr    string `json:"stderr"`
	Truncated bool   `json:"truncated"`
	ElapsedMS int64  `json:"elapsed_ms"`
	Error     string `json:"error,omitempty"`
}

// CmdRunResult is the data of POST /v1/cmd/run.
type CmdRunResult struct {
	Command   string   `json:"command"`
	Args      []string `json:"args"`
	OK        bool     `json:"ok"`
	ExitCode  int      `json:"exit_code"`
	Stdout    string   `json:"stdout"`
	Stderr    string   `json:"stderr"`
	Truncated bool     `json:"truncated"`
	ElapsedMS int64    `json:"elapsed_ms"`
	Error     string   `json:"error,omitempty"`
}
