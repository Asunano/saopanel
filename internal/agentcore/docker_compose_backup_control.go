package agentcore

// P12 backup control at the compose manager: stop and start exactly one
// panel-managed compose project around an export, and the two rollback halves
// a bundle restore needs. `docker compose stop` and `start` address only the
// project named on the fixed command line, so an unrelated stack is never
// touched. Container identity and volumes stay; only the processes stop.

import (
	"context"
	"slices"
	"strings"

	"saopanel/internal/dockerctl"
	"saopanel/pkg/protocol"
)

// StopProject stops the project's running members and reports whether any were
// running. A project with no running container is already quiescent: it needs
// no command and no restart. Any failure returns running=true so the caller can
// attempt `start` and leave the stack as it found it.
func (m *composeManager) StopProject(ctx context.Context, project string) (bool, error) {
	running, _, err := m.stopProject(ctx, project)
	return running, err
}

// StartProject starts the whole project again. It never recreates or removes
// anything, and it is safe to call only when StopProject said running.
func (m *composeManager) StartProject(ctx context.Context, project string) error {
	name, err := dockerctl.NormalizeProject(project)
	if err != nil {
		return err
	}
	if _, _, err := m.locateExisting(ctx, name); err != nil {
		return err
	}
	_, err = m.run(ctx, name, "start")
	return err
}

// projectBackupControl is one export's stop/start pair. It remembers which
// services were running when the project was stopped, so the restart brings
// back exactly those and leaves a service the operator had stopped alone: a
// bare `compose start` would also start a one-shot container that had already
// exited. One export owns one control; StopProject and its deferred
// StartProject run on the same goroutine, and a second export gets its own
// record.
type projectBackupControl struct {
	manager  *composeManager
	services []string
}

func (c *projectBackupControl) StopProject(ctx context.Context, project string) (bool, error) {
	running, services, err := c.manager.stopProject(ctx, project)
	c.services = services
	return running, err
}

func (c *projectBackupControl) StartProject(ctx context.Context, project string) error {
	return c.manager.startProjectServices(ctx, project, c.services)
}

// stopProject is StopProject plus the services that had a running container,
// which the caller needs to restart only those.
func (m *composeManager) stopProject(ctx context.Context, project string) (bool, []string, error) {
	name, err := dockerctl.NormalizeProject(project)
	if err != nil {
		return false, nil, err
	}
	if m == nil || m.client == nil {
		return false, nil, dockerctl.Coded(protocol.CodeDockerUnavailable, "Docker 后端未初始化")
	}
	list, err := m.client.ComposeProjects(ctx)
	if err != nil {
		return false, nil, err
	}
	member := composeProjectNamed(list, name)
	if member == nil || !composeProjectRunning(member) {
		return false, nil, nil
	}
	services := composeProjectRunningServices(member)
	if _, _, err := m.locateExisting(ctx, name); err != nil {
		return true, services, err
	}
	if _, err := m.run(ctx, name, "stop"); err != nil {
		return true, services, err
	}
	return true, services, nil
}

// startProjectServices starts the named services and nothing else. The stop
// itself is unchanged (the whole project is stopped); only the restart is
// narrowed. An empty list runs no command: nothing the compose file defines was
// running, so there is nothing to bring back.
func (m *composeManager) startProjectServices(ctx context.Context, project string, services []string) error {
	name, err := dockerctl.NormalizeProject(project)
	if err != nil {
		return err
	}
	if _, _, err := m.locateExisting(ctx, name); err != nil {
		return err
	}
	args := []string{"start"}
	defined, err := m.servicesOf(ctx, name)
	if err != nil {
		// The compose file cannot be read back. Start the whole project, as
		// the exporter always did, rather than risk leaving the stack down.
		_, err = m.run(ctx, name, "start")
		return err
	}
	// `compose start <name>` refuses a name the file does not define and would
	// then start nothing, so a container still labelled with a service the
	// file no longer has is dropped here instead of being passed on.
	for _, service := range services {
		if slices.Contains(defined, service) && validComposeServiceArg(service) {
			args = append(args, service)
		}
	}
	if len(args) == 1 {
		return nil
	}
	_, err = m.run(ctx, name, args...)
	return err
}

// forgetProjectDir drops the persisted project -> directory mapping and
// nothing else: the directory and its files stay, exactly as a project removal
// leaves a directory it could not empty. A project that was never persisted,
// or whose mapping is already gone, is not an error.
func (m *composeManager) forgetProjectDir(ctx context.Context, project string) error {
	name, err := dockerctl.NormalizeProject(project)
	if err != nil {
		return err
	}
	if m == nil || m.dirs == nil {
		return nil
	}
	if err := m.dirs.Delete(ctx, name); err != nil {
		return dockerctl.Coded(protocol.CodeDockerError, "删除 Compose 项目目录映射失败")
	}
	return nil
}

// downProjectDir takes down what compose created for one directory: the
// containers and the networks, never the volumes (no -v), so the caller can
// then remove the volumes this run created.
func (m *composeManager) downProjectDir(ctx context.Context, dir, project string) error {
	name, err := dockerctl.NormalizeProject(project)
	if err != nil {
		return err
	}
	if m == nil {
		return dockerctl.Coded(protocol.CodeDockerUnavailable, "Docker 后端未初始化")
	}
	_, err = m.runIn(ctx, dir, name, "down", "--remove-orphans")
	return err
}

func composeProjectNamed(list protocol.DockerComposeList, name string) *protocol.DockerComposeProject {
	for i := range list.Projects {
		if strings.EqualFold(list.Projects[i].Name, name) {
			return &list.Projects[i]
		}
	}
	return nil
}

func composeProjectRunning(project *protocol.DockerComposeProject) bool {
	for _, ctr := range project.Containers {
		if ctr.State == "running" || ctr.State == "paused" {
			return true
		}
	}
	return false
}

// composeProjectRunningServices names the services that had a running or
// paused container, in the order the daemon listed them and without repeats. A
// running container without a service label contributes no name; the project
// still counts as running.
func composeProjectRunningServices(project *protocol.DockerComposeProject) []string {
	var out []string
	for _, ctr := range project.Containers {
		if ctr.State != "running" && ctr.State != "paused" {
			continue
		}
		if ctr.Service == "" || slices.Contains(out, ctr.Service) {
			continue
		}
		out = append(out, ctr.Service)
	}
	return out
}

// validComposeServiceArg keeps a service name that came from a container label
// from being read as an option by the compose CLI. Compose's own grammar is
// [A-Za-z0-9][A-Za-z0-9._-]*; anything else never came from a compose file.
func validComposeServiceArg(name string) bool {
	if name == "" {
		return false
	}
	for i, r := range name {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
		case i > 0 && (r == '.' || r == '_' || r == '-'):
		default:
			return false
		}
	}
	return true
}
