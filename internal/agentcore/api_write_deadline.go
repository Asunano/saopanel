package agentcore

// The agent's HTTP server bounds a response with a 30s WriteTimeout, which is
// right for a JSON read and wrong for a Docker operation the panel deliberately
// waits for. These helpers raise the write deadline for the one handler that is
// about to run a long daemon/CLI call, so the panel's larger budget is not cut
// off by a 30s socket write.

import (
	"net/http"
	"time"

	"saopanel/internal/dockerctl"
	"saopanel/pkg/protocol"
)

const writeDeadlineMargin = 30 * time.Second

// extendWriteDeadline raises the connection deadline for this response.
func extendWriteDeadline(w http.ResponseWriter, d time.Duration) {
	if d <= 0 {
		return
	}
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(d))
}

// extendDockerWriteDeadline names the budget of one Docker action. Reads and
// small mutations keep the server default.
func extendDockerWriteDeadline(w http.ResponseWriter, action string) {
	switch action {
	case protocol.DockerActionComposeSave, protocol.DockerActionComposeApply,
		protocol.DockerActionComposeUp, protocol.DockerActionComposeDown,
		protocol.DockerActionComposeRemove:
		extendWriteDeadline(w, dockerctl.Timeout(protocol.DockerActionComposeUp)+writeDeadlineMargin)
	case protocol.DockerActionComposePull, protocol.DockerActionComposeRebuild,
		protocol.DockerActionComposeRestart, protocol.DockerActionComposeBackup:
		// Each of these has its own daemon budget (6 min, 6 min, 2 min, 60 s),
		// so the deadline follows the action instead of one shared compose value.
		extendWriteDeadline(w, dockerctl.Timeout(action)+writeDeadlineMargin)
	case protocol.DockerActionImageSave:
		extendWriteDeadline(w, dockerctl.Timeout(protocol.DockerActionImageSave)+writeDeadlineMargin)
	case protocol.DockerActionPull:
		extendWriteDeadline(w, dockerctl.Timeout(protocol.DockerActionPull)+writeDeadlineMargin)
	case protocol.DockerActionImageRemove, protocol.DockerActionPrune,
		protocol.DockerActionPruneContainers, protocol.DockerActionPruneVolumes,
		protocol.DockerActionPruneNetworks, protocol.DockerActionPruneBuildCache:
		extendWriteDeadline(w, dockerctl.Timeout(protocol.DockerActionPrune)+writeDeadlineMargin)
	case protocol.DockerActionCreate:
		extendWriteDeadline(w, dockerctl.Timeout(protocol.DockerActionCreate)+writeDeadlineMargin)
	case protocol.DockerActionRemove:
		extendWriteDeadline(w, dockerctl.Timeout(protocol.DockerActionRemove)+writeDeadlineMargin)
	case protocol.DockerActionStart, protocol.DockerActionStop, protocol.DockerActionRestart:
		extendWriteDeadline(w, dockerctl.Timeout(protocol.DockerActionStop)+writeDeadlineMargin)
	case protocol.DockerActionLogs:
		extendWriteDeadline(w, dockerctl.Timeout(protocol.DockerActionLogs)+writeDeadlineMargin)
	}
}
