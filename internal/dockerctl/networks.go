package dockerctl

import (
	"context"
	"net/http"
	"sort"

	"saopanel/pkg/protocol"
)

type dockerNetworkRaw struct {
	ID         string `json:"Id"`
	Name       string `json:"Name"`
	Driver     string `json:"Driver"`
	Scope      string `json:"Scope"`
	Internal   bool   `json:"Internal"`
	Attachable bool   `json:"Attachable"`
	Containers map[string]struct {
		Name string `json:"Name"`
	} `json:"Containers"`
}

// ListNetworks returns the unpaginated network projection.
func (c *Client) ListNetworks(ctx context.Context) (protocol.DockerNetworkList, error) {
	return c.ListNetworksPage(ctx, "", 0, 0)
}

func (c *Client) fetchNetworks(ctx context.Context) ([]protocol.DockerNetwork, error) {
	resp, err := c.do(ctx, http.MethodGet, "/networks", nil, nil, protocol.CodeDockerError)
	if err != nil {
		return nil, err
	}
	var rows []dockerNetworkRaw
	if err := decodeResponse(resp, &rows); err != nil {
		return nil, err
	}
	out := make([]protocol.DockerNetwork, 0, len(rows))
	for _, row := range rows {
		n := protocol.DockerNetwork{
			ID: row.ID, Name: row.Name, Driver: row.Driver,
			Scope: row.Scope, Internal: row.Internal, Attachable: row.Attachable,
		}
		for _, ctr := range row.Containers {
			if ctr.Name != "" {
				n.Containers = append(n.Containers, cleanName(ctr.Name))
			}
		}
		sort.Strings(n.Containers)
		out = append(out, n)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}
