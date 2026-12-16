package exec

// Docker skills: create a container, pull an image, and update (recreate) a
// container from an explicit spec. All three reuse the agent's existing docker
// routes; nothing here talks to the Docker daemon directly.

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
	"time"

	"saopanel/pkg/protocol"
	"saopanel/pkg/tool"
)

// dockerSpecArgs is the closed create vocabulary of POST /v1/containers.
type dockerSpecArgs struct {
	Image   string   `json:"image"`
	Name    string   `json:"name,omitempty"`
	Ports   []string `json:"ports,omitempty"`
	Env     []string `json:"env,omitempty"`
	Binds   []string `json:"binds,omitempty"`
	Restart string   `json:"restart,omitempty"`
	Cmd     []string `json:"cmd,omitempty"`
}

func (a dockerSpecArgs) spec() protocol.DockerCreateSpec {
	return protocol.DockerCreateSpec{
		Image: a.Image, Name: a.Name, Ports: a.Ports, Env: a.Env,
		Binds: a.Binds, Restart: a.Restart, Cmd: a.Cmd,
	}
}

type dockerPullArgs struct {
	Reference string `json:"reference"`
}

type dockerUpdateArgs struct {
	// Name is the running container to replace; the new container reuses it.
	Name string `json:"name"`
	// ContainerID is the id to remove; name works too and is used as the
	// destructive confirm token the remove route requires.
	ContainerID string         `json:"container_id,omitempty"`
	Spec        dockerSpecArgs `json:"spec"`
}

const dockerSpecSchema = `{"type":"object","required":["image"],"properties":{
	"image":{"type":"string","description":"镜像引用，如 nginx:1.27"},
	"name":{"type":"string","description":"容器名，白名单内"},
	"ports":{"type":"array","items":{"type":"string"},"description":"宿主机端口:容器端口"},
	"env":{"type":"array","items":{"type":"string"},"description":"KEY=VALUE"},
	"binds":{"type":"array","items":{"type":"string"},"description":"宿主路径:容器路径"},
	"restart":{"type":"string","enum":["no","always","unless-stopped","on-failure"]},
	"cmd":{"type":"array","items":{"type":"string"},"description":"覆盖容器命令"}}}`

func (r *Runner) dockerTools() []tool.Tool {
	return []tool.Tool{
		r.dockerContainerCreateTool(), r.dockerImagePullTool(), r.dockerContainerUpdateTool(),
	}
}

func (r *Runner) dockerContainerCreateTool() tool.Tool {
	return tool.Tool{
		Name: "docker.container.create", Title: "创建容器", Risk: tool.RiskWrite,
		Desc:   "按固定词汇创建并启动一个容器（POST /v1/containers，仅支持 image/name/ports/env/binds/restart/cmd）。",
		Schema: json.RawMessage(dockerSpecSchema),
		Call: r.run("docker", "docker.container.create", func(ctx context.Context, raw json.RawMessage) (any, error) {
			var a dockerSpecArgs
			if err := decodeArgs(raw, &a); err != nil {
				return nil, argsErr(err)
			}
			if strings.TrimSpace(a.Image) == "" {
				return nil, fmt.Errorf("args_invalid: image is required")
			}
			out, err := r.call(ctx, "POST", "/v1/containers", a.spec(),
				approval("docker.container", "write"), 2*time.Minute)
			if err != nil {
				return nil, err
			}
			return dataObject(out), nil
		}),
	}
}

func (r *Runner) dockerImagePullTool() tool.Tool {
	return tool.Tool{
		Name: "docker.image.pull", Title: "拉取镜像", Risk: tool.RiskWrite,
		Desc: "同步拉取镜像并返回结果（POST /v1/images/pull）。大镜像可能耗时数分钟。",
		Schema: json.RawMessage(`{"type":"object","required":["reference"],"properties":{
			"reference":{"type":"string","description":"repo:tag 或 digest"}}}`),
		Call: r.run("docker", "docker.image.pull", func(ctx context.Context, raw json.RawMessage) (any, error) {
			var a dockerPullArgs
			if err := decodeArgs(raw, &a); err != nil {
				return nil, argsErr(err)
			}
			ref := strings.TrimSpace(a.Reference)
			if ref == "" {
				return nil, fmt.Errorf("args_invalid: reference is required")
			}
			out, err := r.call(ctx, "POST", "/v1/images/pull", map[string]string{"reference": ref},
				approval("docker.image.pull", "write"), 10*time.Minute)
			if err != nil {
				return nil, err
			}
			return dataObject(out), nil
		}),
	}
}

func (r *Runner) dockerContainerUpdateTool() tool.Tool {
	return tool.Tool{
		Name: "docker.container.update", Title: "更新容器（重建）", Risk: tool.RiskDestructive,
		Desc: "拉取新镜像后删除原容器并按给定配置重建（POST /v1/images/pull → DELETE /v1/containers/{id} → POST /v1/containers）。" +
			"删除不可回滚：参数必须完整，审批卡会显示将创建的全部字段。",
		Schema: json.RawMessage(`{"type":"object","required":["name","spec"],"properties":{
			"name":{"type":"string","description":"要替换的容器名"},
			"container_id":{"type":"string","description":"容器 id，省略时用 name"},
			"spec":{"type":"object","required":["image"],"properties":{
				"image":{"type":"string"},"name":{"type":"string"},
				"ports":{"type":"array","items":{"type":"string"}},
				"env":{"type":"array","items":{"type":"string"}},
				"binds":{"type":"array","items":{"type":"string"}},
				"restart":{"type":"string"},
				"cmd":{"type":"array","items":{"type":"string"}}}}}}`),
		Call: r.run("docker", "docker.container.update", func(ctx context.Context, raw json.RawMessage) (any, error) {
			var a dockerUpdateArgs
			if err := decodeArgs(raw, &a); err != nil {
				return nil, argsErr(err)
			}
			return r.recreateContainer(ctx, a)
		}),
	}
}

// recreateContainer is pull → remove → create. The remove keeps its destructive
// token; the create is a separate write token, so the agent sees each operation
// as its own approved call.
func (r *Runner) recreateContainer(ctx context.Context, a dockerUpdateArgs) (any, error) {
	name := strings.TrimSpace(a.Name)
	if name == "" {
		return nil, fmt.Errorf("args_invalid: name is required")
	}
	if strings.TrimSpace(a.Spec.Image) == "" {
		return nil, fmt.Errorf("args_invalid: spec.image is required")
	}
	if specName := strings.TrimSpace(a.Spec.Name); specName != "" && specName != name {
		return nil, fmt.Errorf("args_invalid: spec.name must equal name (the container keeps its name)")
	}
	a.Spec.Name = name
	// The remove id becomes a path segment, so it is validated before anything
	// is pulled: a model-supplied "abc?force=true&confirm=abc&zz=" would
	// otherwise inject the query the remove route reads (force/remove_volumes
	// are not part of the approval hash).
	removeID := strings.TrimSpace(a.ContainerID)
	removeField := "container_id"
	if removeID == "" {
		removeID, removeField = name, "name"
	}
	removeID, err := idSegment(removeField, removeID)
	if err != nil {
		return nil, err
	}
	if _, err := r.call(ctx, "POST", "/v1/images/pull",
		map[string]string{"reference": strings.TrimSpace(a.Spec.Image)},
		approval("docker.image.pull", "write"), 10*time.Minute); err != nil {
		return nil, err
	}
	path := "/v1/containers/" + removeID + "?confirm=" + url.QueryEscape(removeID)
	if _, err := r.call(ctx, "DELETE", path, nil,
		approval("docker.container.remove", "destructive"), 2*time.Minute); err != nil {
		return nil, fmt.Errorf("镜像已拉取，但删除原容器失败（容器仍在运行）：%w", err)
	}
	out, err := r.call(ctx, "POST", "/v1/containers", a.Spec.spec(),
		approval("docker.container", "write"), 2*time.Minute)
	if err != nil {
		return nil, fmt.Errorf("原容器已删除，新容器创建失败，需要手动重建：%w", err)
	}
	return map[string]any{"recreated": true, "container": dataObject(out)}, nil
}
