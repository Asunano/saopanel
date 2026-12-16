package dockerctl

// Host-provisioning normalization (P9-3): install, mirror and uninstall. It is
// split from normalize.go because the host actions brought their own four
// fields and the file had reached the architecture budget.

import (
	"strings"

	"saopanel/pkg/protocol"
)

// normalizeHostAction handles the five host actions. handled=false means the
// action belongs to another normalizer.
func normalizeHostAction(req *protocol.DockerManageRequest) (bool, error) {
	switch req.Action {
	case protocol.DockerActionHost, protocol.DockerActionStatus:
		return true, onlyEmpty(req)
	case protocol.DockerActionHostInstall:
		if err := onlyEmptyExcept(req, "confirm", "registry_mirrors", "insecure_registries",
			"http_proxy", "https_proxy", "no_proxy"); err != nil {
			return true, err
		}
		if err := normalizeConfirmField(req); err != nil {
			return true, err
		}
		return true, canonicalMirrorFields(req)
	case protocol.DockerActionHostService:
		return true, normalizeHostService(req)
	case protocol.DockerActionHostMirror:
		return true, normalizeHostMirror(req)
	case protocol.DockerActionHostUninstall:
		if err := onlyEmptyExcept(req, "confirm", "keep_data"); err != nil {
			return true, err
		}
		return true, normalizeConfirmField(req)
	default:
		return false, nil
	}
}

// dockerServiceActions is the closed service vocabulary. The panel cannot name
// a unit, a scope or an argv.
var dockerServiceActions = map[string]bool{"start": true, "stop": true, "restart": true}

// normalizeHostService validates the one verb and requires the confirm phrase.
// The phrase itself is bound to the verb by the agent's approval gate.
func normalizeHostService(req *protocol.DockerManageRequest) error {
	if err := onlyEmptyExcept(req, "service_action", "confirm"); err != nil {
		return err
	}
	action := strings.ToLower(strings.TrimSpace(req.ServiceAction))
	if !dockerServiceActions[action] {
		return Coded(protocol.CodeDockerRequestInvalid, "服务操作只允许 start/stop/restart")
	}
	req.ServiceAction = action
	return normalizeConfirmField(req)
}

// normalizeHostMirror validates the editable daemon.json fields and writes the
// canonical values back into the request, so the backend never re-parses an
// unchecked string.
func normalizeHostMirror(req *protocol.DockerManageRequest) error {
	if err := onlyEmptyExcept(req, "registry_mirrors", "insecure_registries",
		"http_proxy", "https_proxy", "no_proxy"); err != nil {
		return err
	}
	return canonicalMirrorFields(req)
}

// canonicalMirrorFields validates the mirror fields shared by host_mirror and
// the optional install-time mirror, then writes the canonical values back.
func canonicalMirrorFields(req *protocol.DockerManageRequest) error {
	cfg := protocol.DockerMirrorConfig{
		RegistryMirrors: req.RegistryMirrors, InsecureRegistries: req.InsecureRegistries,
	}
	if req.HTTPProxy != "" || req.HTTPSProxy != "" || req.NoProxy != "" {
		cfg.Proxy = &protocol.DockerProxyConfig{
			HTTPProxy: req.HTTPProxy, HTTPSProxy: req.HTTPSProxy, NoProxy: req.NoProxy,
		}
	}
	if err := NormalizeMirrorConfig(&cfg); err != nil {
		return err
	}
	req.RegistryMirrors = cfg.RegistryMirrors
	req.InsecureRegistries = cfg.InsecureRegistries
	req.HTTPProxy, req.HTTPSProxy, req.NoProxy = "", "", ""
	if cfg.Proxy != nil {
		req.HTTPProxy, req.HTTPSProxy, req.NoProxy =
			cfg.Proxy.HTTPProxy, cfg.Proxy.HTTPSProxy, cfg.Proxy.NoProxy
	}
	return nil
}
