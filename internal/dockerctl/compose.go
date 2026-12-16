package dockerctl

import (
	"context"
	"sort"
	"strings"

	"saopanel/pkg/protocol"
)

// ComposeProjects groups containers by their Compose labels. It deliberately
// does not read compose files: the labels are the only source of truth the
// daemon exposes.
func (c *Client) ComposeProjects(ctx context.Context) (protocol.DockerComposeList, error) {
	list, err := c.ListContainers(ctx, true)
	if err != nil {
		return protocol.DockerComposeList{}, err
	}
	return groupCompose(list.Containers), nil
}

func groupCompose(containers []protocol.DockerContainer) protocol.DockerComposeList {
	projects := map[string]*protocol.DockerComposeProject{}
	services := map[string]map[string]bool{}
	for _, ctr := range containers {
		if ctr.ComposeProject == "" {
			continue
		}
		p := projects[ctr.ComposeProject]
		if p == nil {
			p = &protocol.DockerComposeProject{Name: ctr.ComposeProject}
			projects[ctr.ComposeProject] = p
			services[ctr.ComposeProject] = map[string]bool{}
		}
		if p.WorkingDir == "" {
			p.WorkingDir = ctr.ComposeWorkingDir
		}
		if len(p.ConfigFiles) == 0 {
			p.ConfigFiles = append([]string{}, ctr.ComposeConfigFiles...)
		}
		if ctr.ComposeService != "" {
			services[p.Name][ctr.ComposeService] = true
		}
		p.ContainersTotal++
		if ctr.State == "running" || ctr.State == "paused" {
			p.ContainersRunning++
		} else {
			p.ContainersStopped++
		}
		if ctr.Created > 0 && (p.Created == 0 || ctr.Created < p.Created) {
			p.Created = ctr.Created
		}
		p.Containers = append(p.Containers, protocol.DockerComposeContainer{
			ID: ctr.ID, Name: ctr.Name, Service: ctr.ComposeService, State: ctr.State,
			Health: ctr.Health, Ports: ctr.Ports,
			Managed: ctr.Managed, AppID: ctr.AppID,
		})
	}
	out := make([]protocol.DockerComposeProject, 0, len(projects))
	for name, p := range projects {
		for service := range services[name] {
			p.Services = append(p.Services, service)
		}
		if p.Services == nil {
			p.Services = []string{}
		}
		sort.Strings(p.Services)
		sort.Slice(p.Containers, func(i, j int) bool {
			return p.Containers[i].Name < p.Containers[j].Name
		})
		out = append(out, *p)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return protocol.DockerComposeList{Projects: out, Count: len(out)}
}

// ComposeAction starts stopped members (up) or stops running members (down).
// It never removes containers, networks or volumes. A partial failure is
// reported in Failed rather than hidden.
func (c *Client) ComposeAction(ctx context.Context, action, project, confirm string) (protocol.DockerComposeResult, error) {
	project, err := NormalizeProject(project)
	if err != nil {
		return protocol.DockerComposeResult{}, err
	}
	confirm, err = NormalizeConfirm(confirm)
	if err != nil {
		return protocol.DockerComposeResult{}, err
	}
	if action != protocol.DockerActionComposeUp && action != protocol.DockerActionComposeDown {
		return protocol.DockerComposeResult{}, Coded(protocol.CodeDockerUnsupported, "不支持的 Compose 操作")
	}
	if confirm != project {
		return protocol.DockerComposeResult{}, Coded(protocol.CodeDockerConfirmInvalid,
			"请准确输入 Compose 项目名确认")
	}
	list, err := c.ComposeProjects(ctx)
	if err != nil {
		return protocol.DockerComposeResult{}, err
	}
	member := findComposeProject(list, project)
	if member == nil {
		return protocol.DockerComposeResult{}, Coded(protocol.CodeDockerComposeNotFound,
			"未找到该 Compose 项目")
	}
	result := protocol.DockerComposeResult{Project: project, Action: action}
	want := protocol.DockerActionStart
	if action == protocol.DockerActionComposeDown {
		want = protocol.DockerActionStop
	}
	for _, ctr := range member.Containers {
		if !composeNeedsAction(ctr.State, action) {
			continue
		}
		_, err := c.Lifecycle(ctx, want, ctr.ID)
		if err != nil {
			result.Failed = append(result.Failed, ctr.Name)
			continue
		}
		if want == protocol.DockerActionStart {
			result.Started = append(result.Started, ctr.Name)
		} else {
			result.Stopped = append(result.Stopped, ctr.Name)
		}
	}
	return result, nil
}

func findComposeProject(list protocol.DockerComposeList, name string) *protocol.DockerComposeProject {
	for i := range list.Projects {
		if strings.EqualFold(list.Projects[i].Name, name) {
			return &list.Projects[i]
		}
	}
	return nil
}

func composeNeedsAction(state, action string) bool {
	running := state == "running" || state == "paused"
	if action == protocol.DockerActionComposeUp {
		return !running
	}
	return running
}
