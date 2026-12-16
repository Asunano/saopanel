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
// need longer than a status read; the agent sets the outer context too. The
// optional verb disambiguates the host service actions, which share one action
// word but not one budget.
func Timeout(action string, verb ...string) time.Duration {
	switch action {
	case protocol.DockerActionPull, protocol.DockerActionComposeUp, protocol.DockerActionComposeDown,
		protocol.DockerActionComposeSave, protocol.DockerActionComposeApply:
		// A compose save with up runs the CLI (and may pull), exactly like apply.
		return 2 * time.Minute
	case protocol.DockerActionComposePull, protocol.DockerActionComposeRebuild:
		// Pulling new layers and recreating a stack is the slowest compose path.
		return 6 * time.Minute
	case protocol.DockerActionComposeRestart:
		return 2 * time.Minute
	case protocol.DockerActionComposeRemove:
		// `compose down --remove-orphans [--volumes]` stops and deletes through
		// the CLI, which waits out every container's grace period. The 20s
		// default would kill it halfway and leave a half-removed project.
		return 2 * time.Minute
	case protocol.DockerActionComposeBackup:
		return 60 * time.Second
	case protocol.DockerActionImageSave, protocol.DockerActionImageLoad:
		// `docker save`/`load` is size-proportional: a multi-GB archive does
		// not fit the 20s default.
		return 5 * time.Minute
	case protocol.DockerActionCreate:
		return 60 * time.Second
	case protocol.DockerActionPrune, protocol.DockerActionRemove, protocol.DockerActionImageRemove:
		return 90 * time.Second
	case protocol.DockerActionLogs, protocol.DockerActionStats:
		return 30 * time.Second
	case protocol.DockerActionStart:
		return 30 * time.Second
	case protocol.DockerActionStop:
		// Lifecycle sends no ?t=, so the daemon waits out the container's own
		// StopTimeout (compose stop_grace_period). 60s is a ceiling, not a delay:
		// a container whose grace is longer still answers docker_timeout, and the
		// daemon still stops it.
		return 60 * time.Second
	case protocol.DockerActionRestart:
		// A restart is a stop plus a start, so it needs both budgets.
		return 90 * time.Second
	case protocol.DockerActionHostService:
		// start and restart wait for the unit to answer; stop only waits for the
		// daemon to disappear.
		if len(verb) > 0 && verb[0] == "stop" {
			return 60 * time.Second
		}
		if len(verb) > 0 && verb[0] == "start" {
			return 90 * time.Second
		}
		return 90 * time.Second
	case protocol.DockerActionHostMirror:
		return 2 * time.Minute
	case protocol.DockerActionHostUninstall:
		return 5 * time.Minute
	default:
		return 20 * time.Second
	}
}
