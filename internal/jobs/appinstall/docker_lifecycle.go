package appinstall

// Transactional container install/upgrade/remove.
//
// A new container is created beside the old one. The old one is stopped only
// after the candidate exists; the candidate must start and become healthy
// before it gets the final name. Any failure removes the candidate and puts the
// previous container back. Named volumes and {data} bind directories are never
// removed here.

import (
	"context"
	"strings"

	"saopanel/internal/appstore/manifest"
	"saopanel/internal/dockerctl"
	"saopanel/pkg/protocol"
)

func (i *Installer) installDocker(ctx context.Context, app manifest.Manifest, p Progress) error {
	if app.Docker == nil {
		return coded(CodeManifest, "runtime docker has no docker block", nil)
	}
	final := app.Docker.EffectiveContainerName(app.ID)
	base, err := i.dockerSpec(app, final)
	if err != nil {
		return err
	}
	client := i.dockerClient()
	progress(p, 10, "检查 Docker")
	if _, _, err := client.Probe(ctx); err != nil {
		return dockerFailure("Docker daemon 不可用", err)
	}
	old, err := i.findDockerExisting(ctx, app, final)
	if err != nil {
		return err
	}
	progress(p, 25, "拉取镜像")
	if _, err := client.Pull(ctx, base.Image); err != nil {
		return dockerFailure("拉取镜像失败", err)
	}
	candidate := dockerAuxName(final, dockerNameSuffix+"-next")
	wasRunning := old != nil && dockerRunning(old.State)
	candidateID, err := i.bootDockerCandidate(ctx, app, base, candidate, old, wasRunning, p)
	if err != nil {
		return err
	}
	backup := ""
	if old != nil {
		backup = dockerAuxName(final, dockerNameSuffix+"-old")
		_ = i.removeDockerAux(ctx, app, backup)
		if err := client.RenameContainer(ctx, containerID(*old), backup); err != nil {
			return i.abortDocker(ctx, app, candidateID, "", old, wasRunning,
				dockerFailure("保留旧容器失败", err))
		}
	}
	if err := client.RenameContainer(ctx, candidateID, final); err != nil {
		return i.abortDocker(ctx, app, candidateID, backup, old, wasRunning,
			dockerFailure("切换新容器失败", err))
	}
	if backup != "" {
		if err := client.RemoveContainerByID(ctx, containerID(*old), true); err != nil {
			i.log.Warn("remove previous container after upgrade", "app", app.ID, "err", err)
		}
	}
	progress(p, 100, "容器已启动")
	return nil
}

func (i *Installer) bootDockerCandidate(ctx context.Context, app manifest.Manifest,
	base dockerctl.ContainerSpec, candidate string, old *protocol.DockerContainerDetail,
	wasRunning bool, p Progress) (string, error) {
	client := i.dockerClient()
	if err := i.removeDockerAux(ctx, app, candidate); err != nil {
		return "", err
	}
	base.Name = candidate
	progress(p, 45, "创建容器")
	candidateID, err := client.CreateContainer(ctx, base)
	if err != nil {
		return "", dockerFailure("创建容器失败", err)
	}
	if old != nil && wasRunning {
		if err := client.StopContainer(ctx, containerID(*old)); err != nil {
			_ = client.RemoveContainerByID(ctx, candidateID, true)
			return "", dockerFailure("停止旧容器失败", err)
		}
	}
	progress(p, 65, "启动容器")
	if err := client.StartContainer(ctx, candidateID); err != nil {
		return "", i.abortDocker(ctx, app, candidateID, "", old, wasRunning,
			dockerFailure("启动新容器失败", err))
	}
	if err := client.WaitHealthy(ctx, candidateID, dockerWaitTimeout(app.Docker.Healthcheck)); err != nil {
		return "", i.abortDocker(ctx, app, candidateID, "", old, wasRunning,
			dockerFailure("新容器健康检查失败", err))
	}
	return candidateID, nil
}

func (i *Installer) abortDocker(ctx context.Context, app manifest.Manifest, candidateID, backup string,
	old *protocol.DockerContainerDetail, wasRunning bool, cause error) error {
	client := i.dockerClient()
	_ = client.RemoveContainerByID(ctx, candidateID, true)
	if old != nil {
		if backup != "" {
			final := app.Docker.EffectiveContainerName(app.ID)
			if err := client.RenameContainer(ctx, backup, final); err != nil {
				i.log.Error("restore old container name", "app", app.ID, "err", err)
			}
		}
		if wasRunning {
			if err := client.StartContainer(ctx, containerID(*old)); err != nil {
				i.log.Error("restart old container after failed upgrade", "app", app.ID, "err", err)
			}
		}
	}
	return cause
}

func (i *Installer) uninstallDocker(ctx context.Context, app manifest.Manifest, p Progress) error {
	if app.Docker == nil {
		return coded(CodeManifest, "runtime docker has no docker block", nil)
	}
	unlock, err := i.lock(app.ID)
	if err != nil {
		return err
	}
	defer unlock()
	client := i.dockerClient()
	rows, err := client.FindManagedContainers(ctx, app.ID)
	if err != nil {
		return dockerFailure("读取应用容器失败", err)
	}
	if len(rows) == 0 {
		progress(p, 100, "容器已不存在")
		return nil
	}
	for _, row := range rows {
		if dockerRunning(row.State) {
			progress(p, 40, "停止容器")
			if err := client.StopContainer(ctx, row.ID); err != nil {
				return dockerFailure("停止容器失败", err)
			}
		}
		progress(p, 70, "删除容器")
		if err := client.RemoveContainerByID(ctx, row.ID, true); err != nil {
			return dockerFailure("删除容器失败", err)
		}
	}
	progress(p, 100, "容器已删除，数据卷保留")
	return nil
}

func (i *Installer) startDocker(ctx context.Context, app manifest.Manifest) error {
	if app.Docker == nil {
		return coded(CodeManifest, "runtime docker has no docker block", nil)
	}
	detail, err := i.findDockerExisting(ctx, app, app.Docker.EffectiveContainerName(app.ID))
	if err != nil {
		return err
	}
	if detail == nil {
		return coded(CodeNotInstalled, app.ID+" has no managed container", nil)
	}
	client := i.dockerClient()
	if !dockerRunning(detail.State) {
		if err := client.StartContainer(ctx, containerID(*detail)); err != nil {
			return dockerFailure("启动容器失败", err)
		}
	}
	if err := client.WaitHealthy(ctx, containerID(*detail), dockerWaitTimeout(app.Docker.Healthcheck)); err != nil {
		return dockerFailure("容器健康检查失败", err)
	}
	return nil
}

func (i *Installer) stopDocker(ctx context.Context, app manifest.Manifest) error {
	if app.Docker == nil {
		return coded(CodeManifest, "runtime docker has no docker block", nil)
	}
	detail, err := i.findDockerExisting(ctx, app, app.Docker.EffectiveContainerName(app.ID))
	if err != nil || detail == nil {
		return err
	}
	if !dockerRunning(detail.State) {
		return nil
	}
	return dockerFailure("停止容器失败", i.dockerClient().StopContainer(ctx, containerID(*detail)))
}

func (i *Installer) runningDocker(ctx context.Context, app manifest.Manifest) (bool, error) {
	if app.Docker == nil {
		return false, coded(CodeManifest, "runtime docker has no docker block", nil)
	}
	detail, err := i.findDockerExisting(ctx, app, app.Docker.EffectiveContainerName(app.ID))
	if err != nil || detail == nil {
		return false, err
	}
	return dockerRunning(detail.State), nil
}

func (i *Installer) cleanupDocker(ctx context.Context, app manifest.Manifest) {
	if app.Docker == nil {
		return
	}
	candidate := dockerAuxName(app.Docker.EffectiveContainerName(app.ID), dockerNameSuffix+"-next")
	if err := i.removeDockerAux(ctx, app, candidate); err != nil {
		i.log.Warn("cleanup docker candidate", "app", app.ID, "err", err)
	}
}

func (i *Installer) findDockerExisting(ctx context.Context, app manifest.Manifest, name string) (*protocol.DockerContainerDetail, error) {
	client := i.dockerClient()
	detail, err := client.InspectContainer(ctx, name)
	switch {
	case err == nil:
		if !detail.Managed || detail.AppID != app.ID {
			return nil, coded(protocol.CodeDockerConflict,
				"容器 "+name+" 已存在但不属于应用 "+app.ID, nil)
		}
		return &detail, nil
	case dockerctl.CodeOf(err) != protocol.CodeDockerContainerNotFound:
		return nil, dockerFailure("读取容器失败", err)
	}
	rows, err := client.FindManagedContainers(ctx, app.ID)
	if err != nil {
		return nil, dockerFailure("读取应用容器失败", err)
	}
	stable := make([]protocol.DockerContainer, 0, len(rows))
	for _, row := range rows {
		if !strings.HasSuffix(row.Name, dockerNameSuffix+"-next") &&
			!strings.HasSuffix(row.Name, dockerNameSuffix+"-old") {
			stable = append(stable, row)
		}
	}
	if len(stable) > 1 {
		return nil, coded(protocol.CodeDockerConflict,
			"应用 "+app.ID+" 有多个托管容器，请先在 Docker 页清理", nil)
	}
	if len(stable) == 0 {
		return nil, nil
	}
	detail, err = client.InspectContainer(ctx, stable[0].ID)
	if err != nil {
		return nil, dockerFailure("读取应用容器失败", err)
	}
	return &detail, nil
}

func (i *Installer) removeDockerAux(ctx context.Context, app manifest.Manifest, name string) error {
	detail, err := i.dockerClient().InspectContainer(ctx, name)
	if err != nil {
		if dockerctl.CodeOf(err) == protocol.CodeDockerContainerNotFound {
			return nil
		}
		return dockerFailure("读取临时容器失败", err)
	}
	if !detail.Managed || detail.AppID != app.ID {
		return coded(protocol.CodeDockerConflict, "临时容器名 "+name+" 已被占用", nil)
	}
	return dockerFailure("清理临时容器失败",
		i.dockerClient().RemoveContainerByID(ctx, containerID(detail), true))
}

func dockerRunning(state string) bool {
	return state == "running" || state == "restarting" || state == "paused"
}

func dockerFailure(message string, err error) error {
	if err == nil {
		return nil
	}
	code := dockerctl.CodeOf(err)
	if code == "" {
		code = protocol.CodeDockerError
	}
	return coded(code, message, err)
}
