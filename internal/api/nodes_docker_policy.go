package api

// The panel-side Docker policy for the BFF /api/v1 surface. The Docker module
// owns the policy (docker.enabled, docker.allowed_containers, the admin role);
// api cannot import internal/modules, so startup hands the same values in as
// Options.Docker and every v1 Docker route resolves them here. A nil policy is
// disabled: a panel wired without Docker must not answer Docker reads.
//
// The allowlist is resolved against a container's *name*, not the path segment:
// the UI addresses a container by id as often as by name, and an id is not a
// stable allowlist entry. A path that is already an allowed name skips the
// extra inspect, unless it could be an id; anything else is resolved through
// the agent before the read or write is proxied. A container the panel created
// for an installed app is managed through its labels, like the module's
// allowedDetail.

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"time"

	"saopanel/internal/bff"
	"saopanel/internal/dockerctl"
	"saopanel/pkg/protocol"
)

// DockerPolicy is the deployment-level Docker policy, copied from the module's
// Deps at startup. It is read-only after New.
type DockerPolicy struct {
	Enabled           bool
	AllowAll          bool
	AllowedContainers []string
}

// dockerV1Kind reports whether a proxied read kind belongs to the Docker
// surface. The terminal ticket route is separate and keeps its own gate.
func dockerV1Kind(kind string) bool {
	switch kind {
	case "docker", "containers", "images", "networks", "volumes", "compose":
		return true
	default:
		return false
	}
}

// dockerPolicyAllowed reports whether this panel enforces a Docker policy at
// all. A nil policy is treated as disabled, never as "no restrictions".
func (o Options) dockerPolicyAllowed() bool {
	return o.Docker != nil && o.Docker.Enabled
}

// dockerReadGate is the admin + enabled half of every v1 Docker read. The
// allowlist half needs the node address and runs after node resolution.
func (o Options) dockerReadGate(w http.ResponseWriter, r *http.Request, kind string) bool {
	if !dockerV1Kind(kind) {
		return true
	}
	if !o.adminOK(w, r) {
		return false
	}
	// Host provisioning has to work on a machine whose Docker is missing or
	// not enabled yet; the module exempts the same actions.
	if strings.Contains(r.URL.Path, "/v1/docker/host") {
		return true
	}
	return o.dockerEnabledGate(w)
}

// dockerEnabledGate reports docker_disabled without touching a node.
func (o Options) dockerEnabledGate(w http.ResponseWriter) bool {
	if o.dockerPolicyAllowed() {
		return true
	}
	writeError(w, http.StatusServiceUnavailable, protocol.CodeDockerDisabled,
		"Docker 管理默认关闭；在 panel.yaml 设置 docker.enabled: true 并配置白名单")
	return false
}

// Allows applies the module's allowlist grammar through the shared helper:
// an exact name or a prefix ending in "*", allow_all bypassing it, an empty
// list allowing nothing.
func (p *DockerPolicy) Allows(name string) bool {
	if p == nil || !p.Enabled {
		return false
	}
	return dockerctl.ContainerAllowed(p.AllowAll, p.AllowedContainers, name)
}

// dockerContainerRefFromRequest extracts the container reference from
// /v1/containers/{ref} or /v1/containers/{ref}/{logs|stats}. The read proxy
// mounts the collection as a wildcard, so the path is the only source.
func dockerContainerRefFromRequest(r *http.Request) (string, bool) {
	const marker = "/v1/containers/"
	idx := strings.Index(r.URL.Path, marker)
	if idx < 0 {
		return "", false
	}
	rest := r.URL.Path[idx+len(marker):]
	if rest == "" {
		return "", false
	}
	segs := strings.Split(rest, "/")
	if segs[0] == "" || segs[0] == "." || segs[0] == ".." {
		return "", false
	}
	return segs[0], true
}

// dockerRefMayBeID reports whether a path reference could name a container by
// id. Docker ids are hex, so a reference carrying any other byte can only be a
// name and is compared with the allowlist as it stands.
func dockerRefMayBeID(ref string) bool {
	if ref == "" {
		return false
	}
	for i := 0; i < len(ref); i++ {
		c := ref[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') && (c < 'A' || c > 'F') {
			return false
		}
	}
	return true
}

// dockerContainerDetail is the part of the agent's inspect answer the policy
// needs: the resolved name, the app-store labels and the run state.
type dockerContainerDetail struct {
	Name    string `json:"name"`
	Managed bool   `json:"managed"`
	AppID   string `json:"app_id"`
	State   string `json:"state"`
}

// managedApp is the module's second allowlist source (allowlist.go): a
// container this panel created for an installed app stays managed even when
// its name is not in docker.allowed_containers.
func (d dockerContainerDetail) managedApp() bool { return d.Managed && d.AppID != "" }

// dockerContainerReadAllowed applies the allowlist to the one container a read
// names. A list read has no container to check; inspect, logs and stats do.
func (o Options) dockerContainerReadAllowed(w http.ResponseWriter, r *http.Request,
	id, addr string) bool {
	ref, ok := dockerContainerRefFromRequest(r)
	if !ok {
		return o.dockerBatchStatsAllowed(w, r, id, addr)
	}
	_, ok = o.dockerContainerAllowed(w, r, id, addr, ref, agentReadTimeout("containers", r))
	return ok
}

// dockerBatchStatsAllowed applies the same allowlist to the batch stats read
// (GET /v1/docker/stats?ids=a,b,c). The agent samples exactly the listed
// references, so every one is resolved like a single container stats read and
// one denied reference refuses the whole batch: the answer never carries
// partial data. An empty list means "every running container" on the agent, so
// a restrictive allowlist refuses it instead of guessing.
func (o Options) dockerBatchStatsAllowed(w http.ResponseWriter, r *http.Request, id, addr string) bool {
	if !strings.HasSuffix(r.URL.Path, "/v1/docker/stats") {
		return true
	}
	policy := o.Docker
	if policy == nil || policy.AllowAll {
		return true
	}
	if strings.TrimSpace(r.URL.Query().Get("ids")) == "" {
		writeError(w, http.StatusForbidden, "permission_denied",
			"批量 stats 会覆盖所有运行中的容器；白名单模式下请显式列出 ids，或开启 docker.allow_all_containers")
		return false
	}
	for _, part := range strings.Split(r.URL.Query().Get("ids"), ",") {
		ref := strings.TrimSpace(part)
		if ref == "" {
			continue
		}
		if _, ok := o.dockerContainerAllowed(w, r, id, addr, ref, agentReadTimeout("docker", r)); !ok {
			return false
		}
	}
	return true
}

// dockerContainerAllowed applies the allowlist to one container reference and
// returns the agent's resolved detail when it had to ask. A zero detail means
// the policy needed no inspect (allow_all, or a name the allowlist already
// accepts); false means the answer was already written.
//
// A reference that could be an id is always resolved first: a prefix entry
// such as db* would otherwise accept the id db1234… of a container named
// secret without the panel ever learning its name.
func (o Options) dockerContainerAllowed(w http.ResponseWriter, r *http.Request,
	id, addr, ref string, timeout time.Duration) (dockerContainerDetail, bool) {
	policy := o.Docker
	if policy == nil || policy.AllowAll {
		return dockerContainerDetail{}, true
	}
	if !dockerRefMayBeID(ref) && policy.Allows(ref) {
		return dockerContainerDetail{}, true
	}
	return o.dockerContainerResolved(w, r, id, addr, ref, timeout)
}

// dockerContainerResolved resolves ref through the agent and decides on the
// resolved name, like the module's managedContainer: the allowlist, or the
// app-store labels. An agent answer that is not a usable inspect is forwarded
// unchanged (a stale id gets the agent's own 404) and a transport failure is
// mapped by the inventory rules, so nothing reaches the daemon undecided.
func (o Options) dockerContainerResolved(w http.ResponseWriter, r *http.Request,
	id, addr, ref string, timeout time.Duration) (dockerContainerDetail, bool) {
	detail, resp, err := o.dockerContainerInspect(r.Context(), id, addr, ref, timeout)
	if err != nil {
		o.writeInventoryFailure(w, err)
		return dockerContainerDetail{}, false
	}
	if resp.Status != 0 {
		o.writeAgentReadResponse(w, r, id, resp)
		return dockerContainerDetail{}, false
	}
	if detail.Name == "" {
		writeError(w, http.StatusBadGateway, "proxy_failed",
			"the node agent did not resolve the container name")
		return dockerContainerDetail{}, false
	}
	policy := o.Docker
	if policy == nil || policy.AllowAll || policy.Allows(detail.Name) || detail.managedApp() {
		return detail, true
	}
	writeError(w, http.StatusForbidden, "permission_denied",
		"容器 "+detail.Name+" 不在 docker.allowed_containers 白名单")
	return detail, false
}

// dockerContainerInspect reads one container's safe projection through the
// agent. A 2xx envelope carrying a name is the detail (with a zero response);
// any other agent answer is returned as the response to forward, and a
// transport failure as the error. The budget is the caller's own, so a slow
// daemon fails the way the proxied call would have.
func (o Options) dockerContainerInspect(ctx context.Context, nodeID, addr, ref string,
	timeout time.Duration) (dockerContainerDetail, bff.Response, error) {
	if o.BFF == nil {
		return dockerContainerDetail{}, bff.Response{}, bff.ErrAgentAPIUnavailable
	}
	resp, err := o.BFF.Do(ctx, addr, bff.ProxyRequest{
		Method:  http.MethodGet,
		NodeID:  nodeID,
		Path:    "/v1/containers/" + url.PathEscape(ref),
		Timeout: timeout,
	})
	if err != nil {
		return dockerContainerDetail{}, bff.Response{}, err
	}
	if resp.Status < 200 || resp.Status >= 300 {
		return dockerContainerDetail{}, resp, nil
	}
	var env struct {
		OK   bool                  `json:"ok"`
		Data dockerContainerDetail `json:"data"`
	}
	if err := json.Unmarshal(resp.Body, &env); err != nil || !env.OK {
		return dockerContainerDetail{}, resp, nil
	}
	return env.Data, bff.Response{}, nil
}

// dockerWriteBodyAllowed applies the allowlist to a container write and returns
// the body to forward. A create with no name is generated here, because the
// generated name is what the allowlist has to accept; a rename checks both the
// current container and the new name. Other writes forward the body untouched.
func (o Options) dockerWriteBodyAllowed(w http.ResponseWriter, r *http.Request,
	agentPath, id, addr string, body []byte, timeout time.Duration) ([]byte, bool) {
	policy := o.Docker
	if policy == nil {
		return body, true
	}
	if agentPath == "/v1/containers" && r.Method == http.MethodPost {
		return o.dockerCreateAllowed(w, body)
	}
	ref, ok := dockerContainerRefFromRequest(r)
	if !ok {
		return body, true
	}
	if strings.HasSuffix(agentPath, "/rename") {
		return o.dockerRenameAllowed(w, r, id, addr, ref, body, timeout)
	}
	if _, ok := o.dockerContainerAllowed(w, r, id, addr, ref, timeout); !ok {
		return nil, false
	}
	return body, true
}

// dockerRenameAllowed resolves the container first, because the module path
// refuses to rename an app-managed container (create.go): its name is the app
// store's handle. The new name is checked against the allowlist afterwards.
func (o Options) dockerRenameAllowed(w http.ResponseWriter, r *http.Request,
	id, addr, ref string, body []byte, timeout time.Duration) ([]byte, bool) {
	detail, ok := o.dockerContainerResolved(w, r, id, addr, ref, timeout)
	if !ok {
		return nil, false
	}
	if detail.managedApp() {
		writeError(w, http.StatusForbidden, "permission_denied",
			"容器 "+detail.Name+" 由应用 "+detail.AppID+" 托管，不能重命名；请在应用商店升级或卸载")
		return nil, false
	}
	var rename struct {
		Name string `json:"name"`
	}
	if json.Unmarshal(body, &rename) == nil && rename.Name != "" &&
		!o.Docker.Allows(rename.Name) {
		writeError(w, http.StatusForbidden, "permission_denied",
			"新容器名 "+rename.Name+" 不在 docker.allowed_containers 白名单")
		return nil, false
	}
	return body, true
}

// dockerCreateAllowed rewrites a blank create name and checks the result. The
// rewritten bytes become the approval target, so the agent receives exactly the
// name the panel checked.
func (o Options) dockerCreateAllowed(w http.ResponseWriter, body []byte) ([]byte, bool) {
	var spec protocol.DockerCreateSpec
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&spec); err != nil {
		// A malformed body or a field outside the closed create vocabulary is
		// the agent's 422. Forward the original bytes untouched rather than
		// re-marshalling and silently dropping the field.
		return body, true
	}
	if strings.TrimSpace(spec.Name) == "" {
		spec.Name = dockerctl.GeneratedContainerName()
	}
	if o.Docker != nil && !o.Docker.Allows(spec.Name) {
		writeError(w, http.StatusForbidden, "permission_denied",
			"新容器名 "+spec.Name+" 不在 docker.allowed_containers 白名单；"+
				"请填写符合白名单的容器名，或开启“允许所有容器”")
		return nil, false
	}
	rewritten, err := json.Marshal(spec)
	if err != nil {
		return body, true
	}
	return rewritten, true
}
