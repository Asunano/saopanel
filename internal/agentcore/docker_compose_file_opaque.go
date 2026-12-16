package agentcore

// The half of compose file validation that looks at what the document does not
// spell out: every YAML document in the file, and the settings whose real value
// comes from another file or from the environment.
//
// The compose CLI loads every document of a multi-document file and merges them
// per service key, and it expands ${VAR} from the environment and from .env. A
// single yaml.Unmarshal sees only the first document, so this file decodes them
// all and lets the caller check each one. A value the panel cannot resolve is
// not refused — the operator is the admin, and an explicit absolute host path
// is allowed with a warning anyway — but it is reported, so the risk list never
// silently omits a setting that reaches the host.

import (
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"

	"saopanel/internal/dockerctl"
	"saopanel/pkg/protocol"
)

// composeDocument is one YAML document of a compose file: its services and the
// top-level key that pulls in other files.
type composeDocument struct {
	Services map[string]map[string]any `yaml:"services"`
	Include  any                       `yaml:"include"`
}

// decodeComposeDocuments decodes every document of body in file order. A later
// document that is not valid YAML is an error, exactly as it is for the CLI.
func decodeComposeDocuments(body string) ([]composeDocument, error) {
	dec := yaml.NewDecoder(strings.NewReader(body))
	var docs []composeDocument
	for {
		var doc composeDocument
		err := dec.Decode(&doc)
		if errors.Is(err, io.EOF) {
			return docs, nil
		}
		if err != nil {
			return nil, dockerctl.Coded(protocol.CodeDockerComposeInvalid, "YAML 解析失败："+err.Error())
		}
		docs = append(docs, doc)
	}
}

// composeServiceNames is the sorted union of the service names of every
// document: a service defined in a later document is one the CLI will start.
func composeServiceNames(docs []composeDocument) []string {
	set := map[string]bool{}
	for _, doc := range docs {
		for name := range doc.Services {
			set[name] = true
		}
	}
	names := make([]string, 0, len(set))
	for name := range set {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// composeIncludesOtherFiles reports a top-level include in any document. The
// included files are read by the CLI, not by the panel.
func composeIncludesOtherFiles(docs []composeDocument) bool {
	for _, doc := range docs {
		if !emptyComposeList(doc.Include) {
			return true
		}
	}
	return false
}

// composeTopWarning is the wording of a risk note about a top-level key: it has
// no service to name, so it names the key.
func composeTopWarning(key, detail string) string {
	return "顶层 " + key + "（" + detail + "）"
}

// composeOpaqueKeys are the host-reaching keys whose value the CLI may take
// from another file or expand from the environment.
var composeOpaqueKeys = []string{
	"privileged", "network_mode", "pid", "ipc", "userns_mode",
	"cap_add", "devices", "volumes", "build",
}

// composeOpaqueWarnings reports the settings of one service whose effective
// value the panel cannot see: an extends target in another file, and a risky
// key written as ${VAR}. An extends that names a service of the same file adds
// nothing, because that service is validated under its own name.
func composeOpaqueWarnings(name string, svc map[string]any) []string {
	var warnings []string
	if ext, ok := svc["extends"].(map[string]any); ok {
		if file, _ := ext["file"].(string); strings.TrimSpace(file) != "" {
			warnings = append(warnings, composeWarning(name, "extends.file",
				file+" 中的服务配置未经面板校验"))
		}
	}
	for _, key := range composeOpaqueKeys {
		if raw, ok := svc[key]; ok && strings.Contains(fmt.Sprint(raw), "${") {
			warnings = append(warnings, composeWarning(name, key,
				"取值含环境变量 ${…}，展开后的实际值面板无法校验"))
		}
	}
	return warnings
}
