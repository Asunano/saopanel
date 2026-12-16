package dockerctl

import (
	"encoding/json"
	"strings"
	"testing"

	"saopanel/pkg/protocol"
)

func TestNormalizeMirrorConfigRejectsBadValues(t *testing.T) {
	cases := []struct {
		name string
		cfg  protocol.DockerMirrorConfig
		want string
	}{
		{"scheme", protocol.DockerMirrorConfig{RegistryMirrors: []string{"ftp://mirror"}}, "镜像源"},
		{"path", protocol.DockerMirrorConfig{RegistryMirrors: []string{"https://m.example/v2"}}, "路径"},
		{"userinfo", protocol.DockerMirrorConfig{RegistryMirrors: []string{"https://u:p@m.example"}}, "镜像源"},
		{"empty mirror", protocol.DockerMirrorConfig{RegistryMirrors: []string{" "}}, "不能为空"},
		{"insecure scheme", protocol.DockerMirrorConfig{InsecureRegistries: []string{"http://reg:5000"}}, "不带协议"},
		{"insecure path", protocol.DockerMirrorConfig{InsecureRegistries: []string{"reg/path"}}, "CIDR"},
		{"insecure host", protocol.DockerMirrorConfig{InsecureRegistries: []string{"reg:notaport"}}, "主机名"},
		{"proxy scheme", protocol.DockerMirrorConfig{Proxy: &protocol.DockerProxyConfig{HTTPProxy: "socks5://p"}}, "http_proxy"},
		{"proxy userinfo", protocol.DockerMirrorConfig{Proxy: &protocol.DockerProxyConfig{HTTPSProxy: "http://u:p@p"}}, "https_proxy"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := NormalizeMirrorConfig(&tc.cfg)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want %q", err, tc.want)
			}
			if CodeOf(err) != protocol.CodeDockerRequestInvalid {
				t.Fatalf("code = %q", CodeOf(err))
			}
		})
	}
}

func TestNormalizeMirrorConfigCanonicalizes(t *testing.T) {
	cfg := protocol.DockerMirrorConfig{
		RegistryMirrors:    []string{" https://m.example/ ", "https://m.example", "http://m2.example:8080"},
		InsecureRegistries: []string{"reg:5000", "REG:5000", "10.0.0.0/8"},
		Proxy: &protocol.DockerProxyConfig{
			HTTPProxy: " http://proxy:3128 ", NoProxy: " localhost, 127.0.0.1 ,, ",
		},
	}
	if err := NormalizeMirrorConfig(&cfg); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(cfg.RegistryMirrors, ","); got !=
		"https://m.example,http://m2.example:8080" {
		t.Fatalf("mirrors = %q", got)
	}
	if got := strings.Join(cfg.InsecureRegistries, ","); got != "reg:5000,10.0.0.0/8" {
		t.Fatalf("insecure = %q", got)
	}
	if cfg.Proxy == nil || cfg.Proxy.HTTPProxy != "http://proxy:3128" ||
		cfg.Proxy.NoProxy != "localhost,127.0.0.1" {
		t.Fatalf("proxy = %+v", cfg.Proxy)
	}
}

func TestMergeDaemonConfigKeepsUnknownKeys(t *testing.T) {
	base := []byte(`{
  "data-root": "/srv/docker",
  "log-driver": "json-file",
  "registry-mirrors": ["https://old.example"],
  "proxies": {"http-proxy": "http://old:3128", "no-proxy": "localhost"}
}`)
	cfg := protocol.DockerMirrorConfig{
		RegistryMirrors:    []string{"https://new.example"},
		InsecureRegistries: []string{"reg:5000"},
		Proxy: &protocol.DockerProxyConfig{
			HTTPSProxy: "http://proxy:8443", NoProxy: "localhost,10.0.0.0/8",
		},
	}
	merged, err := MergeDaemonConfig(base, cfg)
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(merged, &doc); err != nil {
		t.Fatalf("merged is not JSON: %v\n%s", err, merged)
	}
	if doc["data-root"] != "/srv/docker" || doc["log-driver"] != "json-file" {
		t.Fatalf("unknown keys lost: %s", merged)
	}
	if got := doc["registry-mirrors"].([]any); len(got) != 1 || got[0] != "https://new.example" {
		t.Fatalf("mirrors = %v", doc["registry-mirrors"])
	}
	proxies, ok := doc["proxies"].(map[string]any)
	if !ok {
		t.Fatalf("proxies = %v", doc["proxies"])
	}
	if _, stale := proxies["http-proxy"]; stale {
		t.Fatalf("old http proxy kept: %v", proxies)
	}
	if proxies["https-proxy"] != "http://proxy:8443" ||
		proxies["no-proxy"] != "localhost,10.0.0.0/8" {
		t.Fatalf("proxies = %v", proxies)
	}
}

func TestMergeDaemonConfigClearsKeys(t *testing.T) {
	base := []byte(`{"registry-mirrors":["https://old"],"insecure-registries":["r:1"],"proxies":{"http-proxy":"http://p"}}`)
	merged, err := MergeDaemonConfig(base, protocol.DockerMirrorConfig{})
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]json.RawMessage
	if err := json.Unmarshal(merged, &doc); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{registryMirrorsKey, insecureRegistryKey, proxiesKey} {
		if _, ok := doc[key]; ok {
			t.Fatalf("%s survived an empty config: %s", key, merged)
		}
	}
}

func TestMergeDaemonConfigRefusesBrokenFile(t *testing.T) {
	_, err := MergeDaemonConfig([]byte(`{"registry-mirrors":`), protocol.DockerMirrorConfig{})
	if err == nil || CodeOf(err) != protocol.CodeDockerRequestInvalid {
		t.Fatalf("error = %v", err)
	}
	if _, err := MergeDaemonConfig([]byte(`[]`), protocol.DockerMirrorConfig{}); err == nil {
		t.Fatal("a JSON array is not a daemon.json object")
	}
}

func TestParseDaemonConfigProjectsProxy(t *testing.T) {
	raw := []byte(`{"registry-mirrors":["https://m"],"proxies":{"http-proxy":"http://p","no-proxy":"localhost"}}`)
	cfg, err := ParseDaemonConfig(raw)
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.RegistryMirrors) != 1 || cfg.RegistryMirrors[0] != "https://m" {
		t.Fatalf("mirrors = %v", cfg.RegistryMirrors)
	}
	if cfg.Proxy == nil || cfg.Proxy.HTTPProxy != "http://p" || cfg.Proxy.NoProxy != "localhost" {
		t.Fatalf("proxy = %+v", cfg.Proxy)
	}
	if err := ValidateDaemonConfig([]byte("{")); err == nil {
		t.Fatal("broken JSON must not validate")
	}
}

func TestNormalizeManageRequestHostActions(t *testing.T) {
	req := protocol.DockerManageRequest{
		Action:             protocol.DockerActionHostMirror,
		RegistryMirrors:    []string{" https://m.example/ "},
		InsecureRegistries: []string{"reg:5000"},
		HTTPSProxy:         "http://proxy:8443",
		NoProxy:            "localhost",
	}
	if err := NormalizeManageRequest(&req); err != nil {
		t.Fatal(err)
	}
	if req.RegistryMirrors[0] != "https://m.example" ||
		req.HTTPSProxy != "http://proxy:8443" || req.HTTPProxy != "" ||
		req.NoProxy != "localhost" {
		t.Fatalf("normalized = %+v", req)
	}
	bad := protocol.DockerManageRequest{
		Action: protocol.DockerActionHostMirror, RegistryMirrors: []string{"ftp://m"},
	}
	if err := NormalizeManageRequest(&bad); CodeOf(err) != protocol.CodeDockerRequestInvalid {
		t.Fatalf("bad mirror = %v", err)
	}
	uninstall := protocol.DockerManageRequest{
		Action: protocol.DockerActionHostUninstall, Confirm: "UNINSTALL DOCKER", KeepData: boolTestPtr(true),
	}
	if err := NormalizeManageRequest(&uninstall); err != nil {
		t.Fatal(err)
	}
	field := protocol.DockerManageRequest{
		Action: protocol.DockerActionHostUninstall, Confirm: "UNINSTALL DOCKER", Force: true,
	}
	if err := NormalizeManageRequest(&field); CodeOf(err) != protocol.CodeDockerRequestInvalid {
		t.Fatalf("foreign field = %v", err)
	}
}

func boolTestPtr(v bool) *bool { return &v }
