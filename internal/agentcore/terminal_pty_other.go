//go:build !linux

package agentcore

import (
	"errors"
	"os"
	"os/exec"
)

var errTerminalUnsupported = errors.New("interactive terminals are only implemented on linux")

func startPTY(string, string, []string, uint16, uint16) (*os.File, *exec.Cmd, error) {
	return nil, nil, errTerminalUnsupported
}

func resizePTY(*os.File, uint16, uint16) error { return errTerminalUnsupported }
