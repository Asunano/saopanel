package dockerctl

// /etc/docker/daemon.json editing (P9-3). The daemon file is shared with the
// operator: the panel edits four keys and must keep every other key exactly as
// it found it. Validation and the JSON merge are pure so they can be tested
// without a Docker daemon; the file write itself lives in agentcore, which is
// allowed to touch the host.

import (
	"encoding/json"
	"net"
	"net/url"
	"strconv"
	"strings"

	"saopanel/pkg/protocol"
)

const (
	// DefaultDaemonConfig is the host daemon file. The agent keeps it
	// configurable for tests; production uses this path.
	DefaultDaemonConfig = "/etc/docker/daemon.json"

	maxMirrors          = 10
	maxInsecure         = 32
	maxRegistryEntry    = 255
	maxProxyURLBytes    = 512
	maxNoProxyBytes     = 1024
	registryMirrorsKey  = "registry-mirrors"
	insecureRegistryKey = "insecure-registries"
	proxiesKey          = "proxies"
)

// NormalizeMirrorConfig validates and canonicalizes one mirror edit in place.
// Empty lists are allowed: they remove the key from daemon.json.
func NormalizeMirrorConfig(cfg *protocol.DockerMirrorConfig) error {
	if cfg == nil {
		return requestInvalid("镜像源配置为空")
	}
	mirrors, err := normalizeMirrorList(cfg.RegistryMirrors)
	if err != nil {
		return err
	}
	cfg.RegistryMirrors = mirrors
	insecure, err := normalizeInsecureList(cfg.InsecureRegistries)
	if err != nil {
		return err
	}
	cfg.InsecureRegistries = insecure
	proxy, err := normalizeProxy(cfg.Proxy)
	if err != nil {
		return err
	}
	cfg.Proxy = proxy
	return nil
}

func normalizeMirrorList(in []string) ([]string, error) {
	if len(in) > maxMirrors {
		return nil, requestInvalid("registry-mirrors 最多 " + strconv.Itoa(maxMirrors) + " 个")
	}
	out := make([]string, 0, len(in))
	seen := map[string]bool{}
	for _, raw := range in {
		mirror, err := NormalizeMirrorURL(raw)
		if err != nil {
			return nil, err
		}
		if seen[mirror] {
			continue
		}
		seen[mirror] = true
		out = append(out, mirror)
	}
	return out, nil
}

// NormalizeMirrorURL accepts an http(s) URL with a host and no credentials or
// query. Docker itself rejects an odd mirror later; validating here turns it
// into a 422 before the daemon file is touched.
func NormalizeMirrorURL(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", requestInvalid("镜像源地址不能为空")
	}
	if len(s) > maxRegistryEntry {
		return "", requestInvalid("镜像源地址过长")
	}
	u, err := url.Parse(s)
	if err != nil || u.Scheme != "http" && u.Scheme != "https" || u.Host == "" ||
		u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", requestInvalid("镜像源必须是 https://host[:port] 形式")
	}
	if u.Path != "" && u.Path != "/" {
		return "", requestInvalid("镜像源地址不能带路径")
	}
	if !validRegistryHost(u.Host) {
		return "", requestInvalid("镜像源主机名无效")
	}
	return strings.TrimSuffix(s, "/"), nil
}

// NormalizeInsecureRegistry accepts host[:port] or a CIDR, the two forms the
// Docker daemon documents for insecure-registries. A scheme or path is refused.
func NormalizeInsecureRegistry(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", requestInvalid("insecure-registries 条目不能为空")
	}
	if len(s) > maxRegistryEntry {
		return "", requestInvalid("insecure-registries 条目过长")
	}
	if strings.Contains(s, "://") {
		return "", requestInvalid("insecure-registries 只写 host[:port] 或 CIDR，不带协议")
	}
	if strings.Contains(s, "/") {
		if _, _, err := net.ParseCIDR(s); err != nil {
			return "", requestInvalid("insecure-registries 的 CIDR 无效")
		}
		return s, nil
	}
	if !validRegistryHost(s) {
		return "", requestInvalid("insecure-registries 主机名无效")
	}
	return s, nil
}

func normalizeInsecureList(in []string) ([]string, error) {
	if len(in) > maxInsecure {
		return nil, requestInvalid("insecure-registries 最多 " + strconv.Itoa(maxInsecure) + " 个")
	}
	out := make([]string, 0, len(in))
	seen := map[string]bool{}
	for _, raw := range in {
		host, err := NormalizeInsecureRegistry(raw)
		if err != nil {
			return nil, err
		}
		key := strings.ToLower(host)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, host)
	}
	return out, nil
}

// validRegistryHost accepts a DNS name, an IPv4 address or a bracketed IPv6
// address, each with an optional port. Names are deliberately loose (Docker
// registries are often internal) but never contain a scheme, path or userinfo.
func validRegistryHost(hostport string) bool {
	if hostport == "" || strings.ContainsAny(hostport, " \t/?#@") {
		return false
	}
	host := hostport
	if h, port, err := net.SplitHostPort(hostport); err == nil {
		host = h
		if !validPort(port) {
			return false
		}
	}
	host = strings.Trim(host, "[]")
	if host == "" {
		return false
	}
	if ip := net.ParseIP(host); ip != nil {
		return true
	}
	for _, label := range strings.Split(host, ".") {
		if label == "" || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for _, r := range label {
			if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' ||
				r >= '0' && r <= '9' || r == '-' || r == '_' {
				continue
			}
			return false
		}
	}
	return true
}

func validPort(port string) bool {
	n, err := strconv.Atoi(port)
	return err == nil && n > 0 && n <= 65535
}

// NormalizeProxyURL requires an http(s) proxy address. A proxy URL may carry a
// short path; credentials are refused because daemon.json would expose them in
// the page's status response.
func NormalizeProxyURL(raw, label string) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", nil
	}
	if len(s) > maxProxyURLBytes {
		return "", requestInvalid(label + "过长")
	}
	u, err := url.Parse(s)
	if err != nil || u.Scheme != "http" && u.Scheme != "https" || u.Host == "" ||
		u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", requestInvalid(label + "必须是 http(s)://host[:port] 形式")
	}
	return s, nil
}

func normalizeProxy(in *protocol.DockerProxyConfig) (*protocol.DockerProxyConfig, error) {
	if in == nil {
		return nil, nil
	}
	httpProxy, err := NormalizeProxyURL(in.HTTPProxy, "http_proxy")
	if err != nil {
		return nil, err
	}
	httpsProxy, err := NormalizeProxyURL(in.HTTPSProxy, "https_proxy")
	if err != nil {
		return nil, err
	}
	noProxy, err := normalizeNoProxy(in.NoProxy)
	if err != nil {
		return nil, err
	}
	out := protocol.DockerProxyConfig{HTTPProxy: httpProxy, HTTPSProxy: httpsProxy, NoProxy: noProxy}
	if out.Empty() {
		return nil, nil
	}
	return &out, nil
}

// normalizeNoProxy keeps the operator's comma list but trims it and refuses
// control characters. The entries are deliberately not resolved: no_proxy may
// name hosts that only exist inside containers.
func normalizeNoProxy(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", nil
	}
	if len(s) > maxNoProxyBytes {
		return "", requestInvalid("no_proxy 过长")
	}
	if strings.ContainsAny(s, "\x00\r\n") {
		return "", requestInvalid("no_proxy 含控制字符")
	}
	parts := strings.Split(s, ",")
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		if strings.ContainsAny(part, " \t") {
			return "", requestInvalid("no_proxy 条目不能含空格")
		}
		out = append(out, part)
	}
	return strings.Join(out, ","), nil
}

// MergeDaemonConfig returns the next daemon.json bytes. Unknown keys are kept
// verbatim; the four panel-owned keys are replaced (or removed when empty). An
// invalid existing document is refused rather than overwritten: the operator's
// file may hold the only copy of a hand-written setting.
func MergeDaemonConfig(base []byte, cfg protocol.DockerMirrorConfig) ([]byte, error) {
	doc, err := daemonConfigObject(base)
	if err != nil {
		return nil, err
	}
	if err := putJSONArray(doc, registryMirrorsKey, cfg.RegistryMirrors); err != nil {
		return nil, err
	}
	if err := putJSONArray(doc, insecureRegistryKey, cfg.InsecureRegistries); err != nil {
		return nil, err
	}
	if cfg.Proxy == nil || cfg.Proxy.Empty() {
		delete(doc, proxiesKey)
	} else {
		proxies := map[string]string{}
		if cfg.Proxy.HTTPProxy != "" {
			proxies["http-proxy"] = cfg.Proxy.HTTPProxy
		}
		if cfg.Proxy.HTTPSProxy != "" {
			proxies["https-proxy"] = cfg.Proxy.HTTPSProxy
		}
		if cfg.Proxy.NoProxy != "" {
			proxies["no-proxy"] = cfg.Proxy.NoProxy
		}
		raw, err := json.Marshal(proxies)
		if err != nil {
			return nil, requestInvalid("无法编码代理配置")
		}
		doc[proxiesKey] = raw
	}
	return marshalDaemonConfig(doc)
}

// ParseDaemonConfig projects the panel-owned keys out of daemon.json. A missing
// or invalid document is an error; the caller decides whether to ignore it.
func ParseDaemonConfig(base []byte) (protocol.DockerMirrorConfig, error) {
	doc, err := daemonConfigObject(base)
	if err != nil {
		return protocol.DockerMirrorConfig{}, err
	}
	var out protocol.DockerMirrorConfig
	if err := readJSONArray(doc, registryMirrorsKey, &out.RegistryMirrors); err != nil {
		return protocol.DockerMirrorConfig{}, err
	}
	if err := readJSONArray(doc, insecureRegistryKey, &out.InsecureRegistries); err != nil {
		return protocol.DockerMirrorConfig{}, err
	}
	proxy, err := readProxy(doc[proxiesKey])
	if err != nil {
		return protocol.DockerMirrorConfig{}, err
	}
	out.Proxy = proxy
	return out, nil
}

// ValidateDaemonConfig checks that an existing document is a JSON object. The
// install plan runs this before starting the service: a broken daemon.json
// would make every later start fail with an error that points nowhere.
func ValidateDaemonConfig(base []byte) error {
	_, err := daemonConfigObject(base)
	return err
}

func daemonConfigObject(base []byte) (map[string]json.RawMessage, error) {
	trimmed := strings.TrimSpace(string(base))
	if trimmed == "" {
		return map[string]json.RawMessage{}, nil
	}
	var doc map[string]json.RawMessage
	if err := json.Unmarshal([]byte(trimmed), &doc); err != nil {
		return nil, requestInvalid("daemon.json 不是 JSON 对象：" + err.Error())
	}
	if doc == nil {
		doc = map[string]json.RawMessage{}
	}
	return doc, nil
}

func putJSONArray(doc map[string]json.RawMessage, key string, values []string) error {
	if len(values) == 0 {
		delete(doc, key)
		return nil
	}
	raw, err := json.Marshal(values)
	if err != nil {
		return requestInvalid("无法编码 " + key)
	}
	doc[key] = raw
	return nil
}

func readJSONArray(doc map[string]json.RawMessage, key string, dst *[]string) error {
	raw, ok := doc[key]
	if !ok {
		return nil
	}
	if err := json.Unmarshal(raw, dst); err != nil {
		return requestInvalid("daemon.json 的 " + key + " 不是字符串数组")
	}
	return nil
}

func readProxy(raw json.RawMessage) (*protocol.DockerProxyConfig, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	var proxies map[string]string
	if err := json.Unmarshal(raw, &proxies); err != nil {
		return nil, requestInvalid("daemon.json 的 proxies 不是字符串对象")
	}
	out := protocol.DockerProxyConfig{
		HTTPProxy:  proxies["http-proxy"],
		HTTPSProxy: proxies["https-proxy"],
		NoProxy:    proxies["no-proxy"],
	}
	if out.Empty() {
		return nil, nil
	}
	return &out, nil
}

func marshalDaemonConfig(doc map[string]json.RawMessage) ([]byte, error) {
	raw, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return nil, requestInvalid("无法编码 daemon.json")
	}
	return append(raw, '\n'), nil
}
