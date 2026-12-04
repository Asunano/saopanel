// Package dockerctl is the testable Docker Engine API client used by the node
// agent. It speaks the Unix-socket HTTP API directly: no docker CLI, no shell,
// no arbitrary API path from the panel.
package dockerctl

import (
	"errors"
	"time"

	"saopanel/pkg/protocol"
)

// DefaultSocket is the conventional local Docker Engine endpoint. Operators can
// override it in docker.socket; the path is never accepted from an API caller.
const DefaultSocket = "/var/run/docker.sock"

// Error is a coded Docker failure shared by the agent, the module and tests.
type Error struct {
	CodeName string
	Msg      string
}

func (e *Error) Error() string { return e.Msg }
func (e *Error) Code() string  { return e.CodeName }

// Coded builds an error with a stable docker_* code.
func Coded(code, msg string) error { return &Error{CodeName: code, Msg: msg} }

// CodeOf returns the stable code of err, or "" when it has none.
func CodeOf(err error) string {
	if err == nil {
		return ""
	}
	var coded interface{ Code() string }
	if errors.As(err, &coded) {
		return coded.Code()
	}
	return ""
}

// Timeout is the bounded time an agent call may spend on the daemon. Pulls
// need longer than a status read; the agent sets the outer context too.
func Timeout(action string) time.Duration {
	switch action {
	case protocol.DockerActionPull, protocol.DockerActionComposeUp, protocol.DockerActionComposeDown:
		return 2 * time.Minute
	case protocol.DockerActionCreate:
		return 60 * time.Second
	case protocol.DockerActionPrune, protocol.DockerActionRemove, protocol.DockerActionImageRemove:
		return 90 * time.Second
	case protocol.DockerActionLogs, protocol.DockerActionStats:
		return 30 * time.Second
	default:
		return 20 * time.Second
	}
}
