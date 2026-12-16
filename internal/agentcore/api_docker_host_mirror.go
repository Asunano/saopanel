package agentcore

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"saopanel/pkg/agentapi"
	"saopanel/pkg/protocol"
)

const apiPathDockerHostMirror = "/v1/docker/host/mirror"

func init() { writeToolMethod[apiToolDockerHostMirror] = http.MethodPut }

// dockerHostMirrorRequest is the editable daemon.json surface. registry_mirrors
// and insecure_registries are the wire arrays the page sends; the agent
// canonicalizes them before the file is touched.
type dockerHostMirrorRequest struct {
	RegistryMirrors    dockerStringList `json:"registry_mirrors"`
	InsecureRegistries dockerStringList `json:"insecure_registries"`
	HTTPProxy          string           `json:"http_proxy"`
	HTTPSProxy         string           `json:"https_proxy"`
	NoProxy            string           `json:"no_proxy"`
}

// dockerStringList accepts the two shapes an operator or a script may send: a
// JSON array, or one newline/comma separated string. daemon.json itself only
// ever stores an array; this is purely the request's convenience.
type dockerStringList []string

func (l *dockerStringList) UnmarshalJSON(raw []byte) error {
	var list []string
	if err := json.Unmarshal(raw, &list); err == nil {
		*l = list
		return nil
	}
	var text string
	if err := json.Unmarshal(raw, &text); err != nil {
		return errors.New("expected a string array or one separated string")
	}
	*l = splitListString(text)
	return nil
}

func splitListString(text string) []string {
	fields := strings.FieldsFunc(text, func(r rune) bool { return r == ',' || r == '\n' })
	out := make([]string, 0, len(fields))
	for _, field := range fields {
		if field = strings.TrimSpace(field); field != "" {
			out = append(out, field)
		}
	}
	return out
}

// handleDockerHostMirror answers PUT /v1/docker/host/mirror. It is a settings
// write, not a destructive call: no typed phrase, but the approval token binds
// the exact bytes and the agent writes then restarts Docker.
func (s *APIServer) handleDockerHostMirror(w http.ResponseWriter, r *http.Request, rid string) {
	var req dockerHostMirrorRequest
	if !decodeDockerJSON(w, r, rid, &req) {
		return
	}
	mgr, ok := s.dockerBackend(w, rid)
	if !ok {
		return
	}
	data, err := mgr.Do(r.Context(), protocol.DockerManageRequest{
		Action:          protocol.DockerActionHostMirror,
		RegistryMirrors: []string(req.RegistryMirrors), InsecureRegistries: []string(req.InsecureRegistries),
		HTTPProxy: req.HTTPProxy, HTTPSProxy: req.HTTPSProxy, NoProxy: req.NoProxy,
	})
	if err != nil {
		writeDockerError(w, rid, err)
		return
	}
	s.emitActionAudit(r, "docker.host.mirror", apiToolDockerHostMirror, "host", map[string]any{
		"mirrors": len(req.RegistryMirrors), "insecure_registries": len(req.InsecureRegistries),
	})
	writeAPIJSON(w, http.StatusOK, agentapi.Envelope{OK: true, Data: data, RequestID: rid})
}
