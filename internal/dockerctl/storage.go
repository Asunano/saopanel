package dockerctl

// Volumes and network creation/removal. Both are small Engine API surfaces, but
// both can destroy data, so removal takes the same typed confirmation as a
// container: the name has to be typed after the object was resolved.

import (
	"context"
	"net/http"
	"net/url"
	"regexp"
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
	users, _ := c.volumeUsers(ctx)
	rows := make([]protocol.DockerVolume, 0, len(body.Volumes))
	for _, row := range body.Volumes {
		if q != "" && !strings.Contains(strings.ToLower(row.Name), strings.ToLower(q)) {
			continue
		}
		rows = append(rows, protocol.DockerVolume{
			Name: row.Name, Driver: row.Driver, Mountpoint: row.Mountpoint,
			CreatedAt: row.CreatedAt, Scope: row.Scope, Labels: row.Labels,
			UsedBy: users[row.Name], Anonymous: anonymousVolume(row),
		})
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].Name < rows[j].Name })
	return pageVolumes(rows, limit, offset), nil
}

// dockerVolumeAnonymousLabel is the label Docker sets on a volume it created
// for one container. The 64-hex name check covers older daemons.
const dockerVolumeAnonymousLabel = "com.docker.volume.anonymous"

var volumeHexName = regexp.MustCompile(`^[0-9a-f]{64}$`)

func anonymousVolume(row dockerVolumeRaw) bool {
	if _, ok := row.Labels[dockerVolumeAnonymousLabel]; ok {
		return true
	}
	return volumeHexName.MatchString(row.Name)
}

// volumeUsers maps each named volume to the container names that mount it. The
// scan is one all=1 container list; a failure is not fatal (the page still
// shows the volume, just without attribution).
func (c *Client) volumeUsers(ctx context.Context) (map[string][]string, error) {
	resp, err := c.do(ctx, http.MethodGet, "/containers/json",
		url.Values{"all": {"1"}}, nil, protocol.CodeDockerContainerNotFound)
	if err != nil {
		return nil, err
	}
	var rows []struct {
		Names  []string `json:"Names"`
		Mounts []struct {
			Type string `json:"Type"`
			Name string `json:"Name"`
		} `json:"Mounts"`
	}
	if err := decodeResponse(resp, &rows); err != nil {
		return nil, err
	}
	out := make(map[string][]string, 8)
	for _, row := range rows {
		name := ""
		if len(row.Names) > 0 {
			name = cleanName(row.Names[0])
		}
		for _, mount := range row.Mounts {
			if mount.Type != "volume" || mount.Name == "" || name == "" {
				continue
			}
			out[mount.Name] = append(out[mount.Name], name)
		}
	}
	for name := range out {
		sort.Strings(out[name])
		out[name] = dedupeStrings(out[name])
	}
	return out, nil
}

func dedupeStrings(values []string) []string {
	if len(values) < 2 {
		return values
	}
	out := values[:1]
	for _, value := range values[1:] {
		if value != out[len(out)-1] {
			out = append(out, value)
		}
	}
	return out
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

// RemoveVolume requires the volume name as typed confirmation. A 404 keeps
// docker_container_not_found: the protocol has no volume-specific code.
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
	// The next list must show the network this call just created; a cached
	// three-second-old list would also make RemoveNetwork resolve a name that
	// is not there yet.
	c.invalidateNetworkCache()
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
