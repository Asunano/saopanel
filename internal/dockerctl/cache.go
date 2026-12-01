package dockerctl

// The daemon list endpoint is the one call every Docker page makes. A two to
// three second cache keeps rapid tab switches and search keystrokes from
// re-listing hundreds of containers; write methods invalidate it immediately.

import (
	"context"
	"sync"
	"time"

	"saopanel/pkg/protocol"
)

const listCacheTTL = 3 * time.Second

type containerCache struct {
	at   time.Time
	rows []protocol.DockerContainer
}

type imageCache struct {
	at   time.Time
	rows []protocol.DockerImage
}

type networkCache struct {
	at   time.Time
	rows []protocol.DockerNetwork
}

type listCache struct {
	mu           sync.Mutex
	containers   map[bool]containerCache
	images       imageCache
	networks     networkCache
	containerGen uint64
	imageGen     uint64
	networkGen   uint64
}

func (c *Client) cachedContainers(ctx context.Context, all bool) ([]protocol.DockerContainer, error) {
	c.lists.mu.Lock()
	entry, ok := c.lists.containers[all]
	gen := c.lists.containerGen
	if ok && c.now().Sub(entry.at) < listCacheTTL {
		rows := append([]protocol.DockerContainer(nil), entry.rows...)
		c.lists.mu.Unlock()
		return rows, nil
	}
	c.lists.mu.Unlock()

	rows, err := c.fetchContainers(ctx, all)
	if err != nil {
		return nil, err
	}
	c.lists.mu.Lock()
	if c.lists.containerGen != gen {
		c.lists.mu.Unlock()
		return rows, nil
	}
	if c.lists.containers == nil {
		c.lists.containers = make(map[bool]containerCache)
	}
	c.lists.containers[all] = containerCache{at: c.now(), rows: append([]protocol.DockerContainer(nil), rows...)}
	c.lists.mu.Unlock()
	return rows, nil
}

func (c *Client) cachedImages(ctx context.Context) ([]protocol.DockerImage, error) {
	c.lists.mu.Lock()
	entry := c.lists.images
	gen := c.lists.imageGen
	if !entry.at.IsZero() && c.now().Sub(entry.at) < listCacheTTL {
		rows := append([]protocol.DockerImage(nil), entry.rows...)
		c.lists.mu.Unlock()
		return rows, nil
	}
	c.lists.mu.Unlock()

	rows, err := c.fetchImages(ctx)
	if err != nil {
		return nil, err
	}
	c.lists.mu.Lock()
	if c.lists.imageGen != gen {
		c.lists.mu.Unlock()
		return rows, nil
	}
	c.lists.images = imageCache{at: c.now(), rows: append([]protocol.DockerImage(nil), rows...)}
	c.lists.mu.Unlock()
	return rows, nil
}

func (c *Client) cachedNetworks(ctx context.Context) ([]protocol.DockerNetwork, error) {
	c.lists.mu.Lock()
	entry := c.lists.networks
	gen := c.lists.networkGen
	if !entry.at.IsZero() && c.now().Sub(entry.at) < listCacheTTL {
		rows := append([]protocol.DockerNetwork(nil), entry.rows...)
		c.lists.mu.Unlock()
		return rows, nil
	}
	c.lists.mu.Unlock()

	rows, err := c.fetchNetworks(ctx)
	if err != nil {
		return nil, err
	}
	c.lists.mu.Lock()
	if c.lists.networkGen != gen {
		c.lists.mu.Unlock()
		return rows, nil
	}
	c.lists.networks = networkCache{at: c.now(), rows: append([]protocol.DockerNetwork(nil), rows...)}
	c.lists.mu.Unlock()
	return rows, nil
}

func (c *Client) invalidateContainerCache() {
	c.lists.mu.Lock()
	c.lists.containers = nil
	c.lists.containerGen++
	c.lists.mu.Unlock()
}

func (c *Client) invalidateImageCache() {
	c.lists.mu.Lock()
	c.lists.images = imageCache{}
	c.lists.imageGen++
	c.lists.mu.Unlock()
}

func (c *Client) invalidateNetworkCache() {
	c.lists.mu.Lock()
	c.lists.networks = networkCache{}
	c.lists.networkGen++
	c.lists.mu.Unlock()
}
