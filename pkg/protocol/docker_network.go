package protocol

import "time"

// Network projections live beside the volume projections; the list shape is
// the same paginated envelope the other Docker collections use.

// DockerNetwork is one Docker network with attached container names.
type DockerNetwork struct {
	ID         string   `json:"id"`
	Name       string   `json:"name"`
	Driver     string   `json:"driver"`
	Scope      string   `json:"scope,omitempty"`
	Internal   bool     `json:"internal"`
	Attachable bool     `json:"attachable"`
	Containers []string `json:"containers,omitempty"`
	// IPAM is the daemon's address plan. An empty list is normal for host/none.
	IPAM    []DockerNetworkIPAM `json:"ipam,omitempty"`
	Labels  map[string]string   `json:"labels,omitempty"`
	Created time.Time           `json:"created,omitempty"`
}

// DockerNetworkIPAM is one address pool of a network. Subnet and Gateway are
// the two facts an operator needs to diagnose connectivity; IPRange is shown
// only when the daemon set it.
type DockerNetworkIPAM struct {
	Subnet  string `json:"subnet,omitempty"`
	Gateway string `json:"gateway,omitempty"`
	IPRange string `json:"ip_range,omitempty"`
}

// DockerNetworkList is GET /api/docker/networks.
type DockerNetworkList struct {
	Networks []DockerNetwork `json:"networks"`
	Count    int             `json:"count"`
	Total    int             `json:"total"`
	Limit    int             `json:"limit,omitempty"`
	Offset   int             `json:"offset,omitempty"`
	HasMore  bool            `json:"has_more"`
}
