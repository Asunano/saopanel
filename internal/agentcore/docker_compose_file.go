package agentcore

// Compose file validation: parse, bound, and refuse the settings that are
// equivalent to root on the host. Kept apart from the CLI runner so both halves
// stay inside the file budget.

import (
	"fmt"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"

	"saopanel/internal/dockerctl"
	"saopanel/pkg/protocol"
)

// validateComposeFile parses the body and refuses the handful of settings that
// are equivalent to root on the host. Compose is a power feature, not a way to
// bypass the rules the container form already enforces.
func validateComposeFile(body string) ([]string, error) {
	if strings.TrimSpace(body) == "" {
		return nil, dockerctl.Coded(protocol.CodeDockerComposeInvalid, "compose 文件不能为空")
	}
	if len(body) > composeFileLimit {
		return nil, dockerctl.Coded(protocol.CodeDockerComposeInvalid, "compose 文件超过 128 KiB")
	}
	var doc struct {
		Services map[string]map[string]any `yaml:"services"`
	}
	if err := yaml.Unmarshal([]byte(body), &doc); err != nil {
		return nil, dockerctl.Coded(protocol.CodeDockerComposeInvalid, "YAML 解析失败："+err.Error())
	}
	if len(doc.Services) == 0 {
		return nil, dockerctl.Coded(protocol.CodeDockerComposeInvalid, "compose 文件必须包含 services")
	}
	if len(doc.Services) > maxComposeServices {
		return nil, dockerctl.Coded(protocol.CodeDockerComposeInvalid, "services 最多 64 个")
	}
	names := make([]string, 0, len(doc.Services))
	for name, svc := range doc.Services {
		if err := checkComposeService(name, svc); err != nil {
			return nil, err
		}
		names = append(names, name)
	}
	sort.Strings(names)
	return names, nil
}

func composeServices(body string) ([]string, error) {
	return validateComposeFile(body)
}

func checkComposeService(name string, svc map[string]any) error {
	refuse := func(what string) error {
		return dockerctl.Coded(protocol.CodeDockerComposeInvalid,
			"服务 "+name+" 使用了被拒绝的配置："+what)
	}
	if truthy(svc["privileged"]) {
		return refuse("privileged")
	}
	for _, key := range []string{"network_mode", "pid", "ipc", "userns_mode"} {
		if v, ok := svc[key]; ok && strings.EqualFold(fmt.Sprint(v), "host") {
			return refuse(key + "=host")
		}
	}
	if raw, ok := svc["volumes"].([]any); ok {
		for _, item := range raw {
			if strings.Contains(fmt.Sprint(item), "/var/run/docker.sock") {
				return refuse("挂载 docker.sock")
			}
		}
	}
	return nil
}

func truthy(v any) bool {
	switch value := v.(type) {
	case bool:
		return value
	case string:
		return strings.EqualFold(value, "true") || value == "yes"
	default:
		return false
	}
}

func combineComposeOutput(stdout, stderr []byte) string {
	out := strings.TrimSpace(string(stdout) + "\n" + string(stderr))
	if len(out) > composeOutputLimit {
		out = out[len(out)-composeOutputLimit:]
	}
	return out
}
