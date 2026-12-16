package dockerbackup

import (
	"saopanel/internal/dockerctl"
	"saopanel/pkg/protocol"
)

// coded keeps the Docker error vocabulary: an absent compose file is a compose
// 404, a malformed path is an invalid request, and a write failure stays a
// docker_error. nil falls back to the generic write failure.
func coded(err error, message string) error {
	if err == nil {
		return dockerctl.Coded(protocol.CodeDockerError, message)
	}
	return dockerctl.Coded(protocol.CodeDockerError, message+": "+err.Error())
}

func invalid(message string) error {
	return dockerctl.Coded(protocol.CodeDockerBackupInvalid, message)
}
