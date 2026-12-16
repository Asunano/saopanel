package docker

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"

	"saopanel/internal/core/approval"
	"saopanel/internal/dockerctl"
	"saopanel/pkg/protocol"
)

func (m *Module) handleStatus(w http.ResponseWriter, r *http.Request) {
	if !dockerAdmin(w, r) {
		return
	}
	writeJSON(w, http.StatusOK, m.Status(r.Context()))
}

// serveDocker is the common handler shell: admin session, then one typed
// business call. A disabled module fails inside callAgent with docker_disabled.
func (m *Module) serveDocker(w http.ResponseWriter, r *http.Request,
	fn func(context.Context) (any, error)) {
	if !m.ready(w, r) {
		return
	}
	out, err := fn(r.Context())
	if err != nil {
		writeDockerError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// ready is the first gate for every management route. It runs before query or
// body parsing so a disabled module answers docker_disabled consistently.
func (m *Module) ready(w http.ResponseWriter, r *http.Request) bool {
	if !dockerAdmin(w, r) {
		return false
	}
	if !m.enabled() {
		writeError(w, http.StatusServiceUnavailable, protocol.CodeDockerDisabled,
			"Docker 模块默认关闭；在 panel.yaml 设置 docker.enabled: true 并配置白名单")
		return false
	}
	return true
}

func dockerAdmin(w http.ResponseWriter, r *http.Request) bool {
	if approval.RoleFrom(r.Context()) == "admin" {
		return true
	}
	writeError(w, http.StatusForbidden, protocol.CodeDockerAdminRequired, "administrator role required")
	return false
}

func decodeJSONBody(w http.ResponseWriter, r *http.Request, dst any) error {
	return decodeJSONBodyLimit(w, r, dst, 16<<10)
}

// decodeJSONBodyLimit is decodeJSONBody with an explicit cap, for the one route
// that carries a document (a compose file).
func decodeJSONBodyLimit(w http.ResponseWriter, r *http.Request, dst any, limit int64) error {
	r.Body = http.MaxBytesReader(w, r.Body, limit)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return err
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		if err == nil {
			return errors.New("请求包含多余 JSON 值")
		}
		return err
	}
	return nil
}

func parseBoolQuery(raw string) (bool, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "0", "false", "off", "no":
		return false, nil
	case "1", "true", "on", "yes":
		return true, nil
	default:
		return false, dockerctl.Coded(protocol.CodeDockerRequestInvalid,
			"布尔查询参数必须是 1/0 或 true/false")
	}
}

func parseListQuery(r *http.Request, allowState bool) (string, string, int, int, error) {
	q := r.URL.Query()
	if !allowState && strings.TrimSpace(q.Get("state")) != "" {
		return "", "", 0, 0, dockerctl.Coded(protocol.CodeDockerRequestInvalid,
			"该列表不接受 state 参数")
	}
	limit, err := parseOptionalInt(q.Get("limit"), "limit")
	if err != nil {
		return "", "", 0, 0, err
	}
	offset, err := parseOptionalInt(q.Get("offset"), "offset")
	if err != nil {
		return "", "", 0, 0, err
	}
	query, limit, offset, err := dockerctl.NormalizeListQuery(q.Get("q"), limit, offset)
	if err != nil {
		return "", "", 0, 0, err
	}
	state, err := dockerctl.NormalizeListState(q.Get("state"))
	if err != nil {
		return "", "", 0, 0, err
	}
	return query, state, limit, offset, nil
}

func parseOptionalInt(raw, field string) (int, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0, nil
	}
	n, err := strconv.Atoi(raw)
	if err != nil {
		return 0, dockerctl.Coded(protocol.CodeDockerRequestInvalid,
			field+" 必须是整数")
	}
	return n, nil
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

func writeError(w http.ResponseWriter, status int, code, msg string) {
	writeJSON(w, status, map[string]any{
		"ok":    false,
		"error": map[string]string{"code": code, "message": msg},
	})
}

func writeDockerError(w http.ResponseWriter, err error) {
	code := dockerctl.CodeOf(err)
	if code == "" {
		code = protocol.CodeDockerError
	}
	writeError(w, dockerHTTPStatus(code), code, err.Error())
}

func dockerHTTPStatus(code string) int {
	switch code {
	case protocol.CodeDockerAdminRequired, protocol.CodeDockerNotAllowed:
		return http.StatusForbidden
	case protocol.CodeDockerDisabled, protocol.CodeDockerRootRequired:
		return http.StatusServiceUnavailable
	case protocol.CodeDockerRequestInvalid, protocol.CodeDockerContainerInvalid,
		protocol.CodeDockerImageInvalid, protocol.CodeDockerComposeInvalid,
		protocol.CodeDockerConfirmInvalid, protocol.CodeDockerUnsupported:
		return http.StatusUnprocessableEntity
	case protocol.CodeDockerConflict:
		return http.StatusConflict
	case protocol.CodeDockerContainerNotFound, protocol.CodeDockerImageNotFound,
		protocol.CodeDockerComposeNotFound:
		return http.StatusNotFound
	case protocol.CodeDockerUnavailable, protocol.CodeDockerNodeOffline:
		return http.StatusServiceUnavailable
	case protocol.CodeDockerTimeout:
		return http.StatusGatewayTimeout
	case protocol.CodeDockerError:
		return http.StatusBadGateway
	default:
		return http.StatusInternalServerError
	}
}

type pullRequest struct {
	Reference string `json:"reference"`
}
