package api

// Credential injection for image pulls and pushes (P10 T3).
//
// The browser never holds a registry password after it is saved. It sends the
// image reference (pull) or a saved registry id (push); the panel resolves the
// row, decrypts the password in this process and rewrites the request body the
// BFF approves. The agent sees username/password for one call and persists
// neither. A pull for a public image with no matching row keeps the original
// body and stays anonymous.

import (
	"encoding/json"
	"errors"
	"net/http"

	"saopanel/internal/core/dockerregistry"
)

// injectPullCredential rewrites {"reference":...} with the saved credential for
// the image's registry host. No match returns the input unchanged.
func (o Options) injectPullCredential(w http.ResponseWriter, r *http.Request,
	body []byte) ([]byte, bool) {
	if o.Registries == nil || len(body) == 0 {
		return body, true
	}
	fields, ok := decodeBodyMap(body)
	if !ok {
		return body, true
	}
	if hasCredential(fields) {
		return body, true
	}
	ref, _ := fields["reference"].(string)
	cred, found, err := o.Registries.Resolve(r.Context(), ref)
	if err != nil {
		o.writeDockerRegistryError(w, "pull", err)
		return nil, false
	}
	if !found {
		return body, true
	}
	fields["username"], fields["password"] = cred.Username, cred.Password
	return encodeBodyMap(fields), true
}

// injectPushCredential replaces a browser-sent registry_id with the decrypted
// pair. A temporary username/password still works: the panel only rewrites when
// the id is present, which is the saved-registry path.
func (o Options) injectPushCredential(w http.ResponseWriter, r *http.Request, body []byte) ([]byte, bool) {
	fields, ok := decodeBodyMap(body)
	if !ok {
		return body, true
	}
	id, _ := fields["registry_id"].(string)
	if id == "" {
		return body, true
	}
	if o.Registries == nil {
		writeError(w, http.StatusServiceUnavailable, "docker_registry_unavailable",
			"registry storage is not wired on this panel")
		return nil, false
	}
	cred, err := o.Registries.Credential(r.Context(), id)
	if err != nil {
		// A push that names a saved registry must fail loudly before the agent
		// runs: an unknown id is a stale page, not a request to push anonymously.
		if errors.Is(err, dockerregistry.ErrNotFound) {
			writeError(w, http.StatusUnprocessableEntity, "registry_not_found",
				"所选仓库不存在或没有保存密码，请重新选择")
		} else {
			o.writeDockerRegistryError(w, "push", err)
		}
		return nil, false
	}
	// The daemon sends this pair to the registry the reference names, so a row
	// saved for another host would hand its password to a third party. Refuse
	// the pairing instead of pushing with the wrong credential. The reference
	// is resolved by Docker's rule (`myuser/app:1.0` is Docker Hub); the saved
	// row is compared by its own address.
	ref, _ := fields["reference"].(string)
	if dockerregistry.ReferenceHostOf(ref) != dockerregistry.RegistryHostOf(cred.Server) {
		writeError(w, http.StatusUnprocessableEntity, "registry_mismatch",
			"所选仓库与镜像地址的仓库主机不一致，请重新选择仓库或修改镜像地址")
		return nil, false
	}
	delete(fields, "registry_id")
	fields["username"], fields["password"] = cred.Username, cred.Password
	return encodeBodyMap(fields), true
}

func hasCredential(fields map[string]any) bool {
	username, _ := fields["username"].(string)
	password, _ := fields["password"].(string)
	return username != "" || password != ""
}

func decodeBodyMap(body []byte) (map[string]any, bool) {
	if len(body) == 0 {
		return nil, false
	}
	var fields map[string]any
	if err := json.Unmarshal(body, &fields); err != nil || fields == nil {
		return nil, false
	}
	return fields, true
}

func encodeBodyMap(fields map[string]any) []byte {
	raw, err := json.Marshal(fields)
	if err != nil {
		return nil
	}
	return raw
}
