package agentcore

import (
	"context"
	"strings"

	"saopanel/pkg/protocol"
)

// dockerContainerName resolves the display name the backend's remove confirm
// compares. A client may address a container by id but still has to type its
// name; the approval gate accepts the path id, this lookup turns it into the
// name dockerctl removes with.
func dockerContainerName(ctx context.Context, mgr dockerManager, id string) (string, error) {
	data, err := mgr.Do(ctx, protocol.DockerManageRequest{
		Action: protocol.DockerActionInspect, ID: id,
	})
	if err != nil {
		return "", err
	}
	if detail, ok := data.(protocol.DockerContainerDetail); ok {
		return strings.TrimSpace(detail.Name), nil
	}
	return "", nil
}
