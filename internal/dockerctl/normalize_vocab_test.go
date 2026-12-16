package dockerctl

import (
	"testing"

	"saopanel/pkg/protocol"
)

// TestClosedVocabularyRejectsEnvAndTimestamps pins the two request fields that
// used to slip through the per-action field check: any action accepted them
// because they were missing from the closed vocabulary.
func TestClosedVocabularyRejectsEnvAndTimestamps(t *testing.T) {
	for _, tc := range []struct {
		name string
		req  protocol.DockerManageRequest
	}{
		{"ps+env", protocol.DockerManageRequest{Action: protocol.DockerActionPS, Env: "A=1"}},
		{"ps+timestamps", protocol.DockerManageRequest{Action: protocol.DockerActionPS, Timestamps: true}},
		{"images+env", protocol.DockerManageRequest{Action: protocol.DockerActionImages, Env: "A=1"}},
		{"status+timestamps", protocol.DockerManageRequest{Action: protocol.DockerActionStatus, Timestamps: true}},
		{"inspect+env", protocol.DockerManageRequest{Action: protocol.DockerActionInspect, ID: "web", Env: "A=1"}},
		{"create+timestamps", protocol.DockerManageRequest{
			Action: protocol.DockerActionCreate, Timestamps: true,
			Spec: &protocol.DockerCreateSpec{Image: "nginx:1.27"},
		}},
	} {
		req := tc.req
		if err := NormalizeManageRequest(&req); CodeOf(err) != protocol.CodeDockerRequestInvalid {
			t.Errorf("%s must be refused: err=%v code=%q", tc.name, err, CodeOf(err))
		}
	}
}

// TestClosedVocabularyKeepsLegalEnvAndTimestamps is the other half: the two
// fields still belong to the actions that own them.
func TestClosedVocabularyKeepsLegalEnvAndTimestamps(t *testing.T) {
	logs := protocol.DockerManageRequest{
		Action: protocol.DockerActionLogs, ID: "web", Timestamps: true, Tail: 10,
	}
	if err := NormalizeManageRequest(&logs); err != nil {
		t.Errorf("logs with timestamps = %v", err)
	}
	save := protocol.DockerManageRequest{
		Action: protocol.DockerActionComposeSave, Project: "demo",
		YAML: "services:\n  web:\n    image: nginx\n", Env: "A=1",
	}
	if err := NormalizeManageRequest(&save); err != nil {
		t.Errorf("compose.save with env = %v", err)
	}
}
