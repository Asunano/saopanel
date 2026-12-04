package dockerctl

// Volumes and network creation/removal. Both are small Engine API surfaces, but
// both can destroy data, so removal takes the same typed confirmation as a
// container: the name has to be typed after the object was resolved.

import (
	"context"
	"net/http"
	"net/url"
	"sort"
	"strings"

	"saopanel/pkg/protocol"
)

// NormalizeStorageName accepts a volume or network name. Docker's grammar for
// both is the container-name grammar, so one validator serves all three.
func NormalizeStorageName(raw, label string) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", requestInvalid(label + "不能为空")
	}
	if len(s) > maxContainerRef {
		return "", requestInvalid(label + "过长")
	}
	for i, r := range s {
		ok := r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' ||
			r >= '0' && r <= '9' || i > 0 && strings.ContainsRune("_.-", r)
		if !ok {
			return "", requestInvalid(label + "含非法字符")
		}
	}
	return s, nil
}

type dockerVolumeRaw struct {
	Name       string            `json:"Name"`
	Driver     string            `json:"Driver"`
	Mountpoint string            `json:"Mountpoint"`
	CreatedAt  string            `json:"CreatedAt"`
	Scope      string            `json:"Scope"`
	Labels     map[string]string `json:"Labels"`
}

// ListVolumesPage returns one page of named volumes. The daemon has no paging
// for volumes, so the projection is filtered and sliced here, like images.
func (c *Client) ListVolumesPage(ctx context.Context, q string, limit, offset int) (protocol.DockerVolumeList, error) {
	q, limit, offset, err := NormalizeListQuery(q, limit, offset)
	if err != nil {
		return protocol.DockerVolumeList{}, err
	}
	resp, err := c.do(ctx, http.MethodGet, "/volumes", nil, nil, "")
	if err != nil {
		return protocol.DockerVolumeList{}, err
	}
	var body struct {
		Volumes []dockerVolumeRaw `json:"Volumes"`
	}
	if err := decodeResponse(resp, &body); err != nil {
		return protocol.DockerVolumeList{}, err
	}
	rows := make([]protocol.DockerVolume, 0, len(body.Volumes))
	for _, row := range body.Volumes {
		if q != "" && !strings.Contains(strings.ToLower(row.Name), strings.ToLower(q)) {
			continue
		}
		rows = append(rows, protocol.DockerVolume{
			Name: row.Name, Driver: row.Driver, Mountpoint: row.Mountpoint,
			CreatedAt: row.CreatedAt, Scope: row.Scope, Labels: row.Labels,
		})
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].Name < rows[j].Name })
	return pageVolumes(rows, limit, offset), nil
}

func pageVolumes(rows []protocol.DockerVolume, limit, offset int) protocol.DockerVolumeList {
	out := protocol.DockerVolumeList{Volumes: rows, Count: len(rows), Total: len(rows)}
	if limit <= 0 {
		return out
	}
	if offset > len(rows) {
		offset = len(rows)
	}
	end := offset + limit
	if end > len(rows) {
		end = len(rows)
	}
	out.Volumes = rows[offset:end]
	out.Count = len(out.Volumes)
	out.Limit, out.Offset, out.HasMore = limit, offset, end < len(rows)
	return out
}

// CreateVolume creates one named volume with the local driver.
func (c *Client) CreateVolume(ctx context.Context, name string) (protocol.DockerVolume, error) {
	name, err := NormalizeStorageName(name, "存储卷名")
	if err != nil {
		return protocol.DockerVolume{}, err
	}
	body := []byte(`{"Name":"` + name + `","Driver":"local"}`)
	resp, err := c.do(ctx, http.MethodPost, "/volumes/create", nil, body, "")
	if err != nil {
		return protocol.DockerVolume{}, err
	}
	var raw dockerVolumeRaw
	if err := decodeResponse(resp, &raw); err != nil {
		return protocol.DockerVolume{}, err
	}
	return protocol.DockerVolume{
		Name: raw.Name, Driver: raw.Driver, Mountpoint: raw.Mountpoint,
		CreatedAt: raw.CreatedAt, Scope: raw.Scope, Labels: raw.Labels,
	}, nil
}

// RemoveVolume requires the volume name as typed confirmation.
func (c *Client) RemoveVolume(ctx context.Context, name, confirm string, force bool) (protocol.DockerVolumeRemoveResult, error) {
	name, err := NormalizeStorageName(name, "存储卷名")
	if err != nil {
		return protocol.DockerVolumeRemoveResult{}, err
	}
	confirm, err = NormalizeConfirm(confirm)
	if err != nil {
		return protocol.DockerVolumeRemoveResult{}, err
	}
	if confirm != name {
		return protocol.DockerVolumeRemoveResult{}, Coded(protocol.CodeDockerConfirmInvalid,
			"请准确输入存储卷名称确认删除")
	}
	q := url.Values{}
	if force {
		q.Set("force", "1")
	}
	resp, err := c.do(ctx, http.MethodDelete, "/volumes/"+url.PathEscape(name), q,
		nil, protocol.CodeDockerContainerNotFound)
	if err != nil {
		return protocol.DockerVolumeRemoveResult{}, err
	}
	defer resp.Body.Close()
	if _, err := readAndDiscard(resp); err != nil {
		return protocol.DockerVolumeRemoveResult{}, err
	}
	return protocol.DockerVolumeRemoveResult{Name: name, Removed: true}, nil
}

// CreateNetwork creates one bridge network. Custom drivers are refused: the
// panel only manages the local engine, and an overlay network there is a
// mistake, not a feature.
func (c *Client) CreateNetwork(ctx context.Context, name, driver string) (protocol.DockerNetworkCreateResult, error) {
	name, err := NormalizeStorageName(name, "网络名")
	if err != nil {
		return protocol.DockerNetworkCreateResult{}, err
	}
	if driver = strings.TrimSpace(driver); driver != "" && driver != "bridge" {
		return protocol.DockerNetworkCreateResult{}, requestInvalid("只支持创建 bridge 网络")
	}
	body := []byte(`{"Name":"` + name + `","Driver":"bridge","CheckDuplicate":true}`)
	resp, err := c.do(ctx, http.MethodPost, "/networks/create", nil, body, "")
	if err != nil {
		return protocol.DockerNetworkCreateResult{}, err
	}
	var out struct {
		ID      string `json:"Id"`
		Warning string `json:"Warning"`
	}
	if err := decodeResponse(resp, &out); err != nil {
		return protocol.DockerNetworkCreateResult{}, err
	}
	return protocol.DockerNetworkCreateResult{
		ID: out.ID, Name: name, Driver: "bridge", Warning: out.Warning,
	}, nil
}

// RemoveNetwork resolves the network first so the confirmation can be checked
// against a name, then deletes by id.
func (c *Client) RemoveNetwork(ctx context.Context, id, confirm string) (protocol.DockerNetworkRemoveResult, error) {
	ref, err := NormalizeStorageName(id, "网络 id")
	if err != nil {
		return protocol.DockerNetworkRemoveResult{}, err
	}
	confirm, err = NormalizeConfirm(confirm)
	if err != nil {
		return protocol.DockerNetworkRemoveResult{}, err
	}
	list, err := c.ListNetworks(ctx)
	if err != nil {
		return protocol.DockerNetworkRemoveResult{}, err
	}
	var target *protocol.DockerNetwork
	for i := range list.Networks {
		net := &list.Networks[i]
		if net.ID == ref || net.Name == ref {
			target = net
			break
		}
	}
	if target == nil {
		return protocol.DockerNetworkRemoveResult{}, Coded(protocol.CodeDockerContainerNotFound,
			"未找到该 Docker 网络")
	}
	if confirm != target.Name {
		return protocol.DockerNetworkRemoveResult{}, Coded(protocol.CodeDockerConfirmInvalid,
			"请准确输入网络名称确认删除")
	}
	resp, err := c.do(ctx, http.MethodDelete, "/networks/"+url.PathEscape(target.ID), nil, nil,
		protocol.CodeDockerContainerNotFound)
	if err != nil {
		return protocol.DockerNetworkRemoveResult{}, err
	}
	defer resp.Body.Close()
	if _, err := readAndDiscard(resp); err != nil {
		return protocol.DockerNetworkRemoveResult{}, err
	}
	c.invalidateNetworkCache()
	return protocol.DockerNetworkRemoveResult{ID: target.ID, Name: target.Name, Removed: true}, nil
}
