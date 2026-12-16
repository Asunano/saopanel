package docker

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"saopanel/internal/core/approval"
	"saopanel/pkg/protocol"
	"saopanel/pkg/tool"
)

func TestDockerToolSetAndRisks(t *testing.T) {
	m := enabledModule(&fakeDockerAgent{}, "web")
	tools := m.Tools()
	if len(tools) != 28 {
		t.Fatalf("tools = %d, want 28", len(tools))
	}
	want := map[string]tool.Risk{
		"docker.ps": tool.RiskRead, "docker.inspect": tool.RiskRead,
		"docker.create": tool.RiskWrite, "docker.rename": tool.RiskWrite,
		"docker.start": tool.RiskWrite, "docker.stop": tool.RiskWrite,
		"docker.restart": tool.RiskWrite, "docker.rm": tool.RiskDestructive,
		"docker.logs": tool.RiskRead, "docker.stats": tool.RiskRead,
		"docker.images": tool.RiskRead, "docker.pull": tool.RiskWrite,
		"docker.image_tag": tool.RiskWrite, "docker.image_push": tool.RiskWrite,
		"docker.image_save": tool.RiskWrite,
		"docker.prune":      tool.RiskDestructive, "docker.networks": tool.RiskRead,
		"docker.volumes": tool.RiskRead, "docker.volume_create": tool.RiskWrite,
		"docker.volume_rm": tool.RiskDestructive, "docker.network_create": tool.RiskWrite,
		"docker.network_rm":   tool.RiskDestructive,
		"docker.compose.save": tool.RiskWrite, "docker.compose.apply": tool.RiskWrite,
		"docker.compose.logs": tool.RiskRead, "docker.compose.remove": tool.RiskDestructive,
		"docker.compose.up": tool.RiskWrite, "docker.compose.down": tool.RiskDestructive,
	}
	seen := map[string]bool{}
	for _, item := range tools {
		risk, ok := want[item.Name]
		if !ok {
			t.Fatalf("unexpected tool %s", item.Name)
		}
		if item.Risk != risk {
			t.Fatalf("%s risk = %s, want %s", item.Name, item.Risk, risk)
		}
		if len(item.Schema) == 0 || item.Validate == nil || item.Call == nil {
			t.Fatalf("%s is not callable", item.Name)
		}
		seen[item.Name] = true
	}
	if len(seen) != len(want) {
		t.Fatalf("seen = %v", seen)
	}
}

func TestDockerToolAdminAndValidation(t *testing.T) {
	agent := &fakeDockerAgent{reply: func(protocol.DockerManageRequest) (any, error) {
		return protocol.DockerContainerList{Count: 0}, nil
	}}
	m := enabledModule(agent, "web")
	ps := findDockerTool(t, m, "docker.ps")
	ctx := approval.WithRole(context.Background(), "admin")
	if _, err := ps.Call(ctx, json.RawMessage(`{"all":true}`)); err != nil {
		t.Fatalf("admin ps: %v", err)
	}
	if !agent.last().All {
		t.Fatalf("ps request = %+v", agent.last())
	}
	if err := ps.Validate(json.RawMessage(`{"argv":["ps"]}`)); err == nil {
		t.Fatal("unknown tool field must fail validation")
	}
	_, err := ps.Call(approval.WithRole(context.Background(), "viewer"), nil)
	if codedCode(err) != protocol.CodeDockerNotAllowed {
		t.Fatalf("viewer = %v", err)
	}
	_, err = ps.Call(approval.WithRole(context.Background(), "operator"), nil)
	if codedCode(err) != protocol.CodeDockerNotAllowed {
		t.Fatalf("unknown role = %v", err)
	}
}

// P11 F3: the AI create tool exposes bind_root, forwards it into the spec, and
// no longer describes a bare mount name as a named volume.
func TestDockerCreateToolForwardsBindRoot(t *testing.T) {
	var got protocol.DockerManageRequest
	agent := &fakeDockerAgent{reply: func(req protocol.DockerManageRequest) (any, error) {
		got = req
		return protocol.DockerCreateResult{
			ID: "new-id", Name: req.Spec.Name, Image: req.Spec.Image, Started: true,
		}, nil
	}}
	m := enabledModule(agent, "web-1")
	create := findDockerTool(t, m, "docker.create")
	var schema struct {
		Properties map[string]json.RawMessage `json:"properties"`
	}
	if err := json.Unmarshal(create.Schema, &schema); err != nil {
		t.Fatal(err)
	}
	if _, ok := schema.Properties["bind_root"]; !ok {
		t.Fatal("docker.create schema has no bind_root")
	}
	if strings.Contains(create.Desc, "命名卷") || !strings.Contains(create.Desc, "bind_root") {
		t.Fatalf("docker.create description still promises named volumes: %q", create.Desc)
	}
	raw := json.RawMessage(`{"image":"nginx:alpine","name":"web-1",` +
		`"binds":["data:/data"],"bind_root":"/srv/binds/web-1"}`)
	if err := create.Validate(raw); err != nil {
		t.Fatal(err)
	}
	if _, err := create.Call(approval.WithRole(context.Background(), "admin"), raw); err != nil {
		t.Fatal(err)
	}
	if got.Spec == nil || got.Spec.BindRoot != "/srv/binds/web-1" {
		t.Fatalf("forwarded spec = %+v", got.Spec)
	}
}

func TestDockerToolAllowsEmptyAIRole(t *testing.T) {
	agent := &fakeDockerAgent{reply: func(req protocol.DockerManageRequest) (any, error) {
		switch req.Action {
		case protocol.DockerActionInspect:
			return protocol.DockerContainerDetail{DockerContainer: protocol.DockerContainer{
				ID: "web-id", Name: "web", State: "running",
			}}, nil
		case protocol.DockerActionStart:
			return protocol.DockerContainerAction{ID: req.ID, Action: req.Action}, nil
		default:
			return map[string]any{}, nil
		}
	}}
	m := enabledModule(agent, "web")
	start := findDockerTool(t, m, "docker.start")
	// The AI loop invokes tools with an empty role.
	if _, err := start.Call(context.Background(), json.RawMessage(`{"id":"web"}`)); err != nil {
		t.Fatalf("empty AI role start: %v", err)
	}
	if agent.last().Action != protocol.DockerActionStart {
		t.Fatalf("start did not run: %+v", agent.last())
	}
}

func TestDockerToolWriteStillUsesAllowlist(t *testing.T) {
	agent := &fakeDockerAgent{reply: func(req protocol.DockerManageRequest) (any, error) {
		switch req.Action {
		case protocol.DockerActionInspect:
			return protocol.DockerContainerDetail{DockerContainer: protocol.DockerContainer{
				ID: "db-id", Name: "db",
			}}, nil
		default:
			return map[string]any{}, nil
		}
	}}
	m := enabledModule(agent, "web")
	start := findDockerTool(t, m, "docker.start")
	ctx := approval.WithRole(context.Background(), "admin")
	if err := start.Validate(json.RawMessage(`{"id":"db"}`)); err != nil {
		t.Fatal(err)
	}
	_, err := start.Call(ctx, json.RawMessage(`{"id":"db"}`))
	if codedCode(err) != protocol.CodeDockerNotAllowed {
		t.Fatalf("allowlist = %v", err)
	}
	// The detail is a container read too: the tool must not describe a
	// container this panel does not manage.
	inspect := findDockerTool(t, m, "docker.inspect")
	if _, err := inspect.Call(ctx, json.RawMessage(`{"id":"db"}`)); codedCode(err) != protocol.CodeDockerNotAllowed {
		t.Fatalf("inspect allowlist = %v", err)
	}
}

func TestDockerToolDestructiveConfirmIsForwarded(t *testing.T) {
	agent := &fakeDockerAgent{reply: func(req protocol.DockerManageRequest) (any, error) {
		switch req.Action {
		case protocol.DockerActionInspect:
			return protocol.DockerContainerDetail{DockerContainer: protocol.DockerContainer{
				ID: "web-id", Name: "web",
			}}, nil
		case protocol.DockerActionPrune:
			return protocol.DockerPruneResult{SpaceReclaimed: 1}, nil
		default:
			return map[string]any{}, nil
		}
	}}
	m := enabledModule(agent, "web")
	prune := findDockerTool(t, m, "docker.prune")
	ctx := approval.WithRole(context.Background(), "admin")
	if _, err := prune.Call(ctx, json.RawMessage(`{"confirm":"PRUNE"}`)); err != nil {
		t.Fatal(err)
	}
	if agent.last().Confirm != "PRUNE" {
		t.Fatalf("prune request = %+v", agent.last())
	}
}

func findDockerTool(t *testing.T, m *Module, name string) tool.Tool {
	t.Helper()
	for _, item := range m.Tools() {
		if item.Name == name {
			return item
		}
	}
	t.Fatalf("tool %s not found", name)
	return tool.Tool{}
}

func codedCode(err error) string {
	if err == nil {
		return ""
	}
	var coded interface{ Code() string }
	if errors.As(err, &coded) {
		return coded.Code()
	}
	return ""
}
