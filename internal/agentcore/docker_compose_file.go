package agentcore

// Compose file validation: parse, bound, and warn about the settings a compose
// file can use to reach the host. Kept apart from the CLI runner so both halves
// stay inside the file budget.
//
// This is not a second security policy. The compose file is an operator tool
// and the operator is the panel admin; the admin's policy is that a dangerous
// option is allowed with a warning, never rejected. Only mistakes that make the
// document unusable (or unsafe to store as a panel-owned file) are hard errors:
//
//   - an empty body, unparsable YAML, no services, more than 64 services or a
//     file above 128 KiB;
//   - an invalid project name or project directory (P11 rules), a relative
//     volume source that escapes the project directory, and an absolute volume
//     source with a ".." segment: these are malformed paths rather than an
//     explicit host choice, so the operator is asked to write the clean path.
//
// Every YAML document of the file is checked, because the CLI merges them all
// (docker_compose_file_opaque.go). A setting whose value comes from another
// file (extends, include) or from the environment (${VAR}) cannot be resolved
// here; it is reported like any other accepted risk instead of being guessed.
//
// Everything else that can reach the host — privileged mode, added
// capabilities, devices, host namespaces, the Docker socket, an absolute bind
// outside www/data and a build context outside the project — is accepted and
// reported as a warning naming the service and the key. A warning never
// rewrites the document: the exact bytes the operator sent are written and read
// by the Docker CLI. A remote build context is warned for the same reason: it
// is an explicit operator choice that needs network access, and blocking it
// would not isolate a build that can already run arbitrary commands.

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"saopanel/internal/dockerctl"
	"saopanel/pkg/protocol"
)

// composePolicy is what the file needs from its owner: the host trees a bind
// may reach and the directory a relative build context resolves against. The
// roots are only used to decide whether a bind deserves a warning.
type composePolicy struct {
	roots      []string
	projectDir string
}

// validateComposeFile parses every document of the body, applies the structural
// bounds and returns the service names Docker will see plus the risk warnings of
// the settings it accepts. Warnings are advisory: they never change the stored
// bytes or the CLI argv. A service defined in several documents is checked once
// per document, so a later override can only add to the risk list, never hide a
// setting the CLI will merge in.
func validateComposeFile(body string, policy composePolicy) ([]string, []string, error) {
	if strings.TrimSpace(body) == "" {
		return nil, nil, dockerctl.Coded(protocol.CodeDockerComposeInvalid, "compose 文件不能为空")
	}
	if len(body) > composeFileLimit {
		return nil, nil, dockerctl.Coded(protocol.CodeDockerComposeInvalid, "compose 文件超过 128 KiB")
	}
	docs, err := decodeComposeDocuments(body)
	if err != nil {
		return nil, nil, err
	}
	names := composeServiceNames(docs)
	if len(names) == 0 {
		return nil, nil, dockerctl.Coded(protocol.CodeDockerComposeInvalid, "compose 文件必须包含 services")
	}
	if len(names) > maxComposeServices {
		return nil, nil, dockerctl.Coded(protocol.CodeDockerComposeInvalid, "services 最多 64 个")
	}
	var warnings []string
	if composeIncludesOtherFiles(docs) {
		warnings = append(warnings, composeTopWarning("include",
			"引用其他 compose 文件，其中的服务与挂载未经面板校验"))
	}
	seen := make(map[string]bool, len(names))
	for _, name := range names {
		for _, doc := range docs {
			svc, ok := doc.Services[name]
			if !ok {
				continue
			}
			serviceWarnings, err := checkComposeService(name, svc, policy)
			if err != nil {
				return nil, nil, err
			}
			for _, warning := range serviceWarnings {
				if seen[warning] {
					continue
				}
				seen[warning] = true
				warnings = append(warnings, warning)
			}
		}
	}
	return names, warnings, nil
}

// composeServices keeps the historical services-only answer for the callers
// that only render a list (composeList, compose file, rebuild).
func composeServices(body string, policy composePolicy) ([]string, error) {
	services, _, err := validateComposeFile(body, policy)
	return services, err
}

// composeWarning is the one wording every risk note shares: it starts with the
// service and names the key, so the UI can point at the offending line.
func composeWarning(service, key, detail string) string {
	return "服务 " + service + ": " + key + "（" + detail + "）"
}

// checkComposeService accepts every host-reaching option and returns one
// warning per dangerous key. It only errors for a relative volume source that
// escapes the project directory (see checkComposeRelativeSource).
func checkComposeService(name string, svc map[string]any, policy composePolicy) ([]string, error) {
	var warnings []string
	if truthy(svc["privileged"]) {
		warnings = append(warnings, composeWarning(name, "privileged",
			"容器获得接近宿主 root 的权限"))
	}
	hostModes := []struct{ key, detail string }{
		{"network_mode", "容器与宿主共享网络命名空间"},
		{"pid", "容器可看到并操作宿主进程"},
		{"ipc", "容器与宿主共享 IPC 命名空间"},
		{"userns_mode", "容器使用宿主用户命名空间"},
	}
	for _, mode := range hostModes {
		if v, ok := svc[mode.key]; ok && strings.EqualFold(fmt.Sprint(v), "host") {
			warnings = append(warnings, composeWarning(name, mode.key+"=host", mode.detail))
		}
	}
	if raw, ok := svc["cap_add"]; ok && !emptyComposeList(raw) {
		warnings = append(warnings, composeWarning(name, "cap_add", "授予容器额外内核能力"))
	}
	if raw, ok := svc["devices"]; ok && !emptyComposeList(raw) {
		warnings = append(warnings, composeWarning(name, "devices", "容器可直接访问宿主设备"))
	}
	if raw, ok := svc["volumes"]; ok {
		volumeWarnings, err := checkComposeVolumes(name, raw, policy)
		if err != nil {
			return nil, err
		}
		warnings = append(warnings, volumeWarnings...)
	}
	if raw, ok := svc["build"]; ok {
		buildWarnings, err := checkComposeBuild(name, raw, policy)
		if err != nil {
			return nil, err
		}
		warnings = append(warnings, buildWarnings...)
	}
	warnings = append(warnings, composeOpaqueWarnings(name, svc)...)
	return warnings, nil
}

func emptyComposeList(raw any) bool {
	switch value := raw.(type) {
	case nil:
		return true
	case []any:
		return len(value) == 0
	case string:
		return strings.TrimSpace(value) == ""
	default:
		return false
	}
}

// checkComposeVolumes accepts a named volume and the project-relative short
// syntax, warns about an absolute bind outside www/data, and checks the long
// syntax through its source and type fields.
func checkComposeVolumes(name string, raw any, policy composePolicy) ([]string, error) {
	items, ok := raw.([]any)
	if !ok {
		return nil, nil
	}
	var warnings []string
	for _, item := range items {
		var (
			itemWarnings []string
			err          error
		)
		switch value := item.(type) {
		case string:
			itemWarnings, err = checkComposeVolumeString(name, value, policy)
		case map[string]any:
			itemWarnings, err = checkComposeVolumeMap(name, value, policy)
		}
		if err != nil {
			return nil, err
		}
		warnings = append(warnings, itemWarnings...)
	}
	return warnings, nil
}

func checkComposeVolumeString(name, item string, policy composePolicy) ([]string, error) {
	spec := strings.TrimSpace(item)
	if spec == "" {
		return nil, nil
	}
	source := strings.TrimSpace(strings.SplitN(spec, ":", 2)[0])
	if source == "" {
		return nil, nil
	}
	if strings.HasPrefix(source, "/") {
		return checkComposeHostPath(name, source, policy)
	}
	if err := checkComposeRelativeSource(name, "相对挂载源", source); err != nil {
		return nil, err
	}
	return nil, nil
}

func checkComposeVolumeMap(name string, item map[string]any, policy composePolicy) ([]string, error) {
	source, _ := item["source"].(string)
	source = strings.TrimSpace(source)
	kind, _ := item["type"].(string)
	switch {
	case source == "":
		return nil, nil
	case kind == "bind" || strings.HasPrefix(source, "/") || strings.HasPrefix(source, "."):
		if strings.HasPrefix(source, "/") {
			return checkComposeHostPath(name, source, policy)
		}
		if err := checkComposeRelativeSource(name, "相对挂载源", source); err != nil {
			return nil, err
		}
		return nil, nil
	default:
		// A named volume: the daemon owns the path.
		return nil, nil
	}
}

// checkComposeHostPath reports an absolute bind. It is allowed in full: the
// socket, the host root and any host path are the operator's choice, and the
// panel's www/data trees are the quiet case rather than a rule. A ".." segment
// is still refused as a malformed path: the operator can name the clean path,
// which then gets the normal warning.
func checkComposeHostPath(name, source string, policy composePolicy) ([]string, error) {
	if hasDotDotSegment(source) {
		return nil, composeRefuse(name, "挂载源 "+source+" 路径含 ..")
	}
	clean := filepath.Clean(source)
	resolved, resolveErr := filepath.EvalSymlinks(source)
	if resolveErr == nil {
		resolved = filepath.Clean(resolved)
	}
	if clean == dockerctl.DefaultSocket || (resolveErr == nil && resolved == dockerctl.DefaultSocket) {
		return []string{composeWarning(name, "volumes",
			"挂载 "+dockerctl.DefaultSocket+"，容器可控制宿主 Docker 守护进程")}, nil
	}
	if clean == string(os.PathSeparator) {
		return []string{composeWarning(name, "volumes", "挂载宿主根目录 /，即整个宿主文件系统")}, nil
	}
	if !pathUnderRoots(clean, policy.roots) {
		return []string{composeWarning(name, "volumes",
			"挂载宿主路径 "+source+"，位于面板 www/data 之外")}, nil
	}
	if resolveErr == nil && !pathUnderRoots(resolved, policy.roots) {
		return []string{composeWarning(name, "volumes",
			"挂载源 "+source+" 经符号链接指向面板目录之外")}, nil
	}
	return nil, nil
}

// relativeEscapes reports whether a relative source leaves the project
// directory. filepath.Clean hides a leading ".." only after it is kept as the
// first segment, which is why the check is on the cleaned path.
func relativeEscapes(source string) bool {
	if source == "" || source == "." {
		return false
	}
	clean := filepath.Clean(source)
	return clean == ".." || strings.HasPrefix(clean, ".."+string(os.PathSeparator))
}

func pathUnderRoots(clean string, roots []string) bool {
	for _, root := range roots {
		root = filepath.Clean(strings.TrimSpace(root))
		if root == "" || root == "/" {
			continue
		}
		if clean == root || strings.HasPrefix(clean, root+string(os.PathSeparator)) {
			return true
		}
	}
	return false
}

// checkComposeRelativeSource keeps a relative volume source (or a build
// Dockerfile) inside the project's own directory. The compose CLI resolves it
// against the project directory, which the panel owns, so "../.." is the only
// way it can leave. That is a malformed-panel-file error, not a risk warning:
// the operator can always name the absolute host path explicitly, which is
// allowed with a warning.
func checkComposeRelativeSource(name, key, source string) error {
	if !relativeEscapes(source) {
		return nil
	}
	return composeRefuse(name, key+" "+source+" 越过项目目录")
}

// checkComposeBuild warns about a build context outside the project directory
// or a remote one. Both are allowed: the context is read by the Docker daemon
// on this host (or cloned by it for a remote URL) and the build itself already
// runs arbitrary commands, so refusing the location would not isolate anything.
func checkComposeBuild(name string, raw any, policy composePolicy) ([]string, error) {
	context := "."
	switch value := raw.(type) {
	case string:
		context = value
	case map[string]any:
		if v, ok := value["context"].(string); ok {
			context = v
		}
		if dockerfile, ok := value["dockerfile"].(string); ok {
			if err := checkComposeRelativeSource(name, "build.dockerfile 相对路径", dockerfile); err != nil {
				return nil, err
			}
		}
	}
	context = strings.TrimSpace(context)
	if context == "" || context == "." {
		return nil, nil
	}
	if strings.Contains(context, "://") || strings.HasPrefix(context, "git@") {
		return []string{composeWarning(name, "build.context",
			context+" 从远程地址构建，需要网络访问")}, nil
	}
	if strings.HasPrefix(context, "/") {
		if !pathUnderRoots(filepath.Clean(context), []string{policy.projectDir}) {
			return []string{composeWarning(name, "build.context",
				context+" 位于项目目录之外")}, nil
		}
		return nil, nil
	}
	if relativeEscapes(context) {
		return []string{composeWarning(name, "build.context",
			context+" 位于项目目录之外")}, nil
	}
	return nil, nil
}

func composeRefuse(service, what string) error {
	return dockerctl.Coded(protocol.CodeDockerComposeInvalid,
		"服务 "+service+" 使用了被拒绝的配置："+what)
}

// truthy reads a YAML 1.1 boolean. yaml.v3 keeps `yes` and `on` as strings;
// the CLI accepts both as true (with a deprecation warning), so they warn too.
func truthy(v any) bool {
	switch value := v.(type) {
	case bool:
		return value
	case string:
		return strings.EqualFold(value, "true") || value == "yes" || strings.EqualFold(value, "on")
	case int:
		return value == 1
	case float64:
		return value == 1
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
