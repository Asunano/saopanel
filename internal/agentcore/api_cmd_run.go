package agentcore

// POST /v1/cmd/run: one admin-allowlisted absolute binary executed directly
// with an argv array. The panel's ai.exec.allow list is the gate; the agent
// enforces the wire shape, the approval token and the execution sandbox
// (minimal env, cwd=/, no shell, 15s timeout, 32 KiB per stream).

import (
	"context"
	"net/http"
	"path/filepath"
	"strings"
)

type cmdRunRequest struct {
	Command string   `json:"command"`
	Args    []string `json:"args"`
}

func (s *APIServer) handleCmdRun(w http.ResponseWriter, r *http.Request, rid string) {
	var req cmdRunRequest
	if !decodeStrictBody(w, r, rid, cmdBodyMaxBytes, &req) {
		return
	}
	args, msg := validateCmdRun(req)
	if msg != "" {
		writeAPIError(w, http.StatusUnprocessableEntity, codeArgsInvalid, msg, rid)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), cmdRunTimeout)
	defer cancel()
	argv := append([]string{req.Command}, args...)
	out := runFixedArgv(ctx, argv, cmdMaxOutput, cmdMaxOutput)
	res := cmdRunResult(req.Command, args, out)
	s.emitActionAudit(r, "cmd.run", apiToolCmdRun, req.Command,
		map[string]any{"args_count": len(args), "exit_code": res.ExitCode, "ok": res.OK})
	writeAPIJSON(w, http.StatusOK, envelopeData(res, rid))
}

func validateCmdRun(req cmdRunRequest) ([]string, string) {
	command := req.Command
	switch {
	case command == "":
		return nil, "command is required"
	case len(command) > cmdRunMaxCommandBytes:
		return nil, "command is longer than 512 bytes"
	case strings.ContainsRune(command, 0):
		return nil, "command contains NUL"
	case !filepath.IsAbs(command):
		return nil, "command must be an absolute path"
	case containsDotDotSegment(command) || filepath.Clean(command) != command:
		return nil, "command must be a clean absolute path without .."
	}
	if len(req.Args) > cmdRunMaxArgs {
		return nil, "args has more than 32 items"
	}
	for _, arg := range req.Args {
		if len(arg) > cmdRunMaxArgBytes {
			return nil, "an arg is longer than 1024 bytes"
		}
		if strings.ContainsRune(arg, 0) {
			return nil, "an arg contains NUL"
		}
	}
	return append([]string{}, req.Args...), ""
}

func containsDotDotSegment(path string) bool {
	for _, segment := range strings.Split(path, "/") {
		if segment == ".." {
			return true
		}
	}
	return false
}

func cmdRunResult(command string, args []string, out fixedExecResult) CmdRunResult {
	stdout, stderr, trunc := clampCombinedOutput(out.stdout, out.stderr,
		out.stdoutTrunc, out.stderrTrunc, cmdMaxOutput)
	res := CmdRunResult{
		Command: command, Args: args,
		OK:       out.exitCode == 0 && !out.timedOut && !out.startErr,
		ExitCode: out.exitCode, Stdout: stdout, Stderr: stderr,
		Truncated: trunc, ElapsedMS: out.elapsedMS,
	}
	applyExecErrorToResult(&res, out)
	return res
}
