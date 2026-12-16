package agentcore

// Helpers of docker_tool.go that keep it inside the 400-line architecture
// budget: the label-level compose verbs with their stored-project fallback,
// and the action whose daemon budget a request runs under.

import (
	"context"

	"saopanel/internal/dockerctl"
	"saopanel/pkg/protocol"
)

// composeMemberAction starts or stops the members of one project through the
// engine client. A project the daemon does not know by label is not a 404
// while the agent still stores a file for it: up applies the stored file and
// down has nothing to stop, so it answers an empty result. Without a stored
// file the daemon's docker_compose_not_found stands.
func (d *agentDocker) composeMemberAction(ctx context.Context, req protocol.DockerManageRequest) (any, error) {
	out, err := d.client.ComposeAction(ctx, req.Action, req.Project, req.Confirm)
	if err == nil || dockerctl.CodeOf(err) != protocol.CodeDockerComposeNotFound || d.compose == nil {
		return out, err
	}
	if _, fileErr := d.compose.File(ctx, req.Project); fileErr != nil {
		return out, err
	}
	if req.Action == protocol.DockerActionComposeDown {
		return protocol.DockerComposeResult{Project: req.Project, Action: req.Action}, nil
	}
	return d.compose.Apply(ctx, req.Project)
}

// dockerBudgetAction names the action whose daemon budget a request runs under.
// A compose.save that pulls before starting spends the 6-minute pull budget,
// exactly as the HTTP path does, not the 2 minutes of a plain save.
func dockerBudgetAction(req protocol.DockerManageRequest) string {
	if req.Action == protocol.DockerActionComposeSave && req.Pull {
		return protocol.DockerActionComposePull
	}
	return req.Action
}
