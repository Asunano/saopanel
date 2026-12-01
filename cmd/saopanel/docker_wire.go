package main

// Docker management needs the node link but not the security center. Keeping
// this handover in its own file mirrors the Redis wiring and avoids touching
// unrelated module assembly.

import (
	"context"
	"sort"

	"saopanel/internal/core/nodehub"
	"saopanel/internal/core/registry"
	appstorepkg "saopanel/internal/modules/appstore"
	dockerpkg "saopanel/internal/modules/docker"
)

func wireDockerNode(reg *registry.Registry, hub *nodehub.Hub) {
	if reg == nil || hub == nil {
		return
	}
	module, ok := reg.Get(dockerpkg.Name)
	if !ok {
		return
	}
	m, ok := module.(*dockerpkg.Module)
	if !ok {
		return
	}
	m.SetAgent(hub)
	wireAppstoreDocker(reg, m)
}

// wireAppstoreDocker gives runtime: docker app cards a live state projection
// without making either module import the other. The adapter owns the mapping;
// the appstore module only sees the small ContainerStatus value.
func wireAppstoreDocker(reg *registry.Registry, dockerModule *dockerpkg.Module) {
	module, ok := reg.Get(appstorepkg.Name)
	if !ok {
		return
	}
	store, ok := module.(*appstorepkg.Module)
	if !ok {
		return
	}
	store.SetContainerStatus(appDockerStatus{module: dockerModule})
}

type appDockerStatus struct {
	module *dockerpkg.Module
}

func (a appDockerStatus) AppContainerStatus(ctx context.Context, appID, name string) (appstorepkg.ContainerStatus, error) {
	detail, err := a.module.AppContainer(ctx, appID, name)
	if err != nil {
		return appstorepkg.ContainerStatus{}, err
	}
	ports := make([]int, 0, len(detail.Ports))
	seen := map[int]bool{}
	for _, port := range detail.Ports {
		if port.PublicPort > 0 && !seen[port.PublicPort] {
			seen[port.PublicPort] = true
			ports = append(ports, port.PublicPort)
		}
	}
	sort.Ints(ports)
	return appstorepkg.ContainerStatus{
		State: detail.State, Health: detail.Health, Image: detail.Image, Ports: ports,
	}, nil
}
