package dockerctl

import (
	"strconv"
	"strings"
	"unicode"

	"saopanel/pkg/protocol"
)

const (
	maxContainerRef = 128
	maxImageRef     = 255
	maxProject      = 128
	maxConfirm      = 256
	maxTail         = 5000
	defaultTail     = 200
	maxListLimit    = 500
	maxListOffset   = 1_000_000
	maxQuery        = 128
)

// NormalizeManageRequest validates the closed request shape and every field
// used by the selected action. Unknown actions and fields that do not belong to
// an action are rejected before any daemon call.
func NormalizeManageRequest(req *protocol.DockerManageRequest) error {
	if req == nil {
		return requestInvalid("Docker 请求为空")
	}
	req.Action = strings.TrimSpace(req.Action)
	// Volumes and networks have their own switch; keeping them out of this one
	// is what makes both functions fit the line budget.
	if handled, err := normalizeStorage(req); handled {
		return err
	}
	if handled, err := normalizeComposeAction(req); handled {
		return err
	}
	if handled, err := normalizeImageAction(req); handled {
		return err
	}
	switch req.Action {
	case protocol.DockerActionStatus, protocol.DockerActionCompose, protocol.DockerActionHost:
		return onlyEmpty(req)
	case protocol.DockerActionHostInstall:
		if err := onlyEmptyExcept(req, "confirm"); err != nil {
			return err
		}
		return normalizeConfirmField(req)
	case protocol.DockerActionImages, protocol.DockerActionNetworks:
		if err := onlyEmptyExcept(req, "q", "limit", "offset"); err != nil {
			return err
		}
		return normalizeList(req)
	case protocol.DockerActionPS:
		if err := onlyEmptyExcept(req, "all", "q", "state", "limit", "offset"); err != nil {
			return err
		}
		return normalizeList(req)
	case protocol.DockerActionInspect, protocol.DockerActionStart,
		protocol.DockerActionStop, protocol.DockerActionRestart,
		protocol.DockerActionStats:
		return normalizeContainerAction(req)
	case protocol.DockerActionCreate:
		return normalizeCreate(req)
	case protocol.DockerActionRename:
		return normalizeRename(req)
	case protocol.DockerActionLogs:
		return normalizeLogs(req)
	case protocol.DockerActionRemove:
		return normalizeRemove(req)
	case protocol.DockerActionPull, protocol.DockerActionPullStart:
		return normalizePull(req)
	case protocol.DockerActionPullStatus, protocol.DockerActionPullCancel:
		return onlyEmpty(req)
	case protocol.DockerActionImageRemove:
		return normalizeImageRemove(req)
	case protocol.DockerActionPrune:
		return normalizePrune(req)
	case protocol.DockerActionComposeUp, protocol.DockerActionComposeDown:
		return normalizeCompose(req)
	default:
		return Coded(protocol.CodeDockerUnsupported, "不支持的 Docker 操作")
	}
}

func normalizeContainerAction(req *protocol.DockerManageRequest) error {
	if err := onlyEmptyExcept(req, "id"); err != nil {
		return err
	}
	return normalizeContainerField(req)
}

func normalizeLogs(req *protocol.DockerManageRequest) error {
	if err := onlyEmptyExcept(req, "id", "tail"); err != nil {
		return err
	}
	if err := normalizeContainerField(req); err != nil {
		return err
	}
	if req.Tail == 0 {
		req.Tail = defaultTail
	}
	if req.Tail < 1 || req.Tail > maxTail {
		return requestInvalid("日志 tail 必须在 1-5000 之间")
	}
	return nil
}

func normalizeRemove(req *protocol.DockerManageRequest) error {
	if err := onlyEmptyExcept(req, "id", "confirm", "force"); err != nil {
		return err
	}
	if err := normalizeContainerField(req); err != nil {
		return err
	}
	return normalizeConfirmField(req)
}

func normalizePull(req *protocol.DockerManageRequest) error {
	if err := onlyEmptyExcept(req, "reference"); err != nil {
		return err
	}
	ref, err := NormalizeImageRef(req.Reference)
	if err != nil {
		return err
	}
	req.Reference = ref
	return nil
}

func normalizeImageRemove(req *protocol.DockerManageRequest) error {
	if err := onlyEmptyExcept(req, "reference", "confirm", "force"); err != nil {
		return err
	}
	ref, err := NormalizeImageRef(req.Reference)
	if err != nil {
		return err
	}
	req.Reference = ref
	return normalizeConfirmField(req)
}

func normalizePrune(req *protocol.DockerManageRequest) error {
	if err := onlyEmptyExcept(req, "confirm"); err != nil {
		return err
	}
	return normalizeConfirmField(req)
}

func normalizeCompose(req *protocol.DockerManageRequest) error {
	if err := onlyEmptyExcept(req, "project", "confirm"); err != nil {
		return err
	}
	project, err := NormalizeProject(req.Project)
	if err != nil {
		return err
	}
	req.Project = project
	return normalizeConfirmField(req)
}

func normalizeContainerField(req *protocol.DockerManageRequest) error {
	id, err := NormalizeContainerRef(req.ID)
	if err != nil {
		return err
	}
	req.ID = id
	return nil
}

func normalizeList(req *protocol.DockerManageRequest) error {
	q, limit, offset, err := NormalizeListQuery(req.Query, req.Limit, req.Offset)
	if err != nil {
		return err
	}
	req.Query, req.Limit, req.Offset = q, limit, offset
	state, err := NormalizeListState(req.State)
	if err != nil {
		return err
	}
	req.State = state
	return nil
}

func normalizeConfirmField(req *protocol.DockerManageRequest) error {
	confirm, err := NormalizeConfirm(req.Confirm)
	if err != nil {
		return err
	}
	req.Confirm = confirm
	return nil
}

func onlyEmpty(req *protocol.DockerManageRequest) error {
	return onlyEmptyExcept(req)
}

func onlyEmptyExcept(req *protocol.DockerManageRequest, allowed ...string) error {
	set := make(map[string]bool, len(allowed))
	for _, key := range allowed {
		set[key] = true
	}
	for key := range usedFields(req) {
		if !set[key] {
			return requestInvalid("该 Docker 操作不接受字段 " + key)
		}
	}
	return nil
}

// usedFields is the closed field vocabulary of one request, independent of the
// action; onlyEmptyExcept intersects it with what the action accepts.
func usedFields(req *protocol.DockerManageRequest) map[string]bool {
	used := map[string]bool{}
	for key, value := range map[string]bool{
		"id": req.ID != "", "name": req.Name != "", "project": req.Project != "",
		"reference": req.Reference != "", "tail": req.Tail != 0, "all": req.All,
		"q": req.Query != "", "state": req.State != "", "limit": req.Limit != 0,
		"offset": req.Offset != 0, "confirm": req.Confirm != "", "force": req.Force,
		"driver": req.Driver != "", "yaml": req.YAML != "", "spec": req.Spec != nil,
		"remove_volumes": req.RemoveVolumes, "path": req.Path != "",
		"dockerfile": req.Dockerfile != "", "username": req.Username != "",
		"password": req.Password != "",
	} {
		if value {
			used[key] = true
		}
	}
	return used
}

// NormalizeListState maps the card's coarse filter onto Docker states. Empty and
// "all" mean no filter.
func NormalizeListState(raw string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "all":
		return "", nil
	case "running":
		return "running", nil
	case "stopped":
		return "stopped", nil
	default:
		return "", requestInvalid("state 必须是 all、running 或 stopped")
	}
}

// NormalizeListQuery validates the shared list page/search fields. limit=0
// keeps the historical unpaginated behaviour; a positive limit is capped so a
// client cannot ask one request to render an unbounded daemon.
func NormalizeListQuery(q string, limit, offset int) (string, int, int, error) {
	q = strings.TrimSpace(q)
	if len(q) > maxQuery || strings.ContainsAny(q, "\x00\r\n") {
		return "", 0, 0, requestInvalid("搜索词过长或含控制字符")
	}
	if limit < 0 || limit > maxListLimit {
		return "", 0, 0, requestInvalid("limit 必须在 0-500 之间")
	}
	if offset < 0 || offset > maxListOffset {
		return "", 0, 0, requestInvalid("offset 必须在 0-1000000 之间")
	}
	return q, limit, offset, nil
}

// NormalizeContainerRef accepts a Docker container id or name. Docker names
// cannot contain whitespace, slash or control characters; allowing them here
// would turn a path segment into an API path.
func NormalizeContainerRef(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", containerInvalid("容器 id 或名称不能为空")
	}
	if len(s) > maxContainerRef {
		return "", containerInvalid("容器 id 或名称过长")
	}
	for i, r := range s {
		ok := r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' ||
			r >= '0' && r <= '9' || i > 0 && strings.ContainsRune("_.-", r)
		if !ok {
			return "", containerInvalid("容器 id 或名称含非法字符")
		}
	}
	return s, nil
}

// NormalizeImageRef accepts a repository:tag or repository@sha256 reference.
// The character set is deliberately narrower than Docker's grammar because the
// value becomes one URL path segment.
func NormalizeImageRef(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", imageInvalid("镜像引用不能为空")
	}
	if len(s) > maxImageRef {
		return "", imageInvalid("镜像引用过长")
	}
	if strings.Contains(s, "..") || strings.Contains(s, "//") ||
		strings.HasPrefix(s, "/") || strings.HasSuffix(s, "/") {
		return "", imageInvalid("镜像引用格式无效")
	}
	for _, r := range s {
		ok := r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' ||
			r >= '0' && r <= '9' || strings.ContainsRune("._/:@-", r)
		if !ok {
			return "", imageInvalid("镜像引用含非法字符")
		}
	}
	return s, nil
}

// NormalizeProject accepts a Compose project name from the closed label
// grammar. Docker Compose uses lower-case names in practice, but upper case is
// accepted so an old project is not made unmanageable.
func NormalizeProject(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", Coded(protocol.CodeDockerComposeInvalid, "Compose 项目名不能为空")
	}
	if len(s) > maxProject {
		return "", Coded(protocol.CodeDockerComposeInvalid, "Compose 项目名过长")
	}
	for i, r := range s {
		ok := r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' ||
			r >= '0' && r <= '9' || i > 0 && strings.ContainsRune("_.-", r)
		if !ok {
			return "", Coded(protocol.CodeDockerComposeInvalid, "Compose 项目名含非法字符")
		}
	}
	return s, nil
}

// NormalizeConfirm is a typed-confirmation token, never a command. The caller
// compares it to the resolved name or the literal PRUNE.
func NormalizeConfirm(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", Coded(protocol.CodeDockerConfirmInvalid, "需要输入名称确认")
	}
	if len(s) > maxConfirm {
		return "", Coded(protocol.CodeDockerConfirmInvalid, "确认内容过长")
	}
	for _, r := range s {
		if unicode.IsControl(r) || r == '\uFFFD' {
			return "", Coded(protocol.CodeDockerConfirmInvalid, "确认内容含非法字符")
		}
	}
	return s, nil
}

// NormalizeTail parses the HTTP tail query. An empty value uses 200.
func NormalizeTail(raw string) (int, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return defaultTail, nil
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 1 || n > maxTail {
		return 0, requestInvalid("tail 必须在 1-5000 之间")
	}
	return n, nil
}

func requestInvalid(msg string) error {
	return Coded(protocol.CodeDockerRequestInvalid, msg)
}

func containerInvalid(msg string) error {
	return Coded(protocol.CodeDockerContainerInvalid, msg)
}

func imageInvalid(msg string) error {
	return Coded(protocol.CodeDockerImageInvalid, msg)
}
