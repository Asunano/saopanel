package dockerbackup

// What a compose document contributes to a bundle: service names, image
// references, named-volume references and project-relative binds. The parser is
// intentionally small: it reads the fields the bundle can carry and records
// everything else it cannot. It never rewrites or re-serializes the compose
// file; the exact bytes are stored under compose/.

import (
	"fmt"
	"path/filepath"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"

	"saopanel/internal/dockerctl"
)

type composePlan struct {
	services    []string
	images      []string
	volumes     []volumeRef
	binds       []bindRef
	warnings    []string
	unsupported []string
}

type volumeRef struct {
	Key      string
	Name     string
	Source   string
	Service  string
	External bool
}

type bindRef struct {
	Service string
	Source  string
	Path    string
}

type topVolume struct {
	Name     string
	External bool
}

// parseComposePlan reads a compose document. An empty document, missing
// services or a malformed project name is a hard error: the bundle would not be
// a project. A feature the exporter cannot carry is recorded in unsupported and
// does not abort the export.
func parseComposePlan(body, project string) (composePlan, error) {
	var doc struct {
		Services map[string]map[string]any `yaml:"services"`
		Volumes  map[string]any            `yaml:"volumes"`
		Configs  map[string]any            `yaml:"configs"`
		Secrets  map[string]any            `yaml:"secrets"`
		Include  []any                     `yaml:"include"`
	}
	if strings.TrimSpace(body) == "" {
		return composePlan{}, invalid("compose 文件不能为空")
	}
	if err := yaml.Unmarshal([]byte(body), &doc); err != nil {
		return composePlan{}, invalid("YAML 解析失败：" + err.Error())
	}
	if len(doc.Services) == 0 {
		return composePlan{}, invalid("compose 文件必须包含 services")
	}
	if len(doc.Services) > 64 {
		return composePlan{}, invalid("services 最多 64 个")
	}
	defs := parseTopVolumes(doc.Volumes)
	plan := composePlan{}
	plan.unsupported = append(plan.unsupported, unpackedFileNotes(doc.Configs, "configs", false)...)
	plan.unsupported = append(plan.unsupported, unpackedFileNotes(doc.Secrets, "secrets", true)...)
	plan.unsupported = append(plan.unsupported, includeNotes(doc.Include)...)
	names := make([]string, 0, len(doc.Services))
	for name := range doc.Services {
		names = append(names, name)
	}
	sort.Strings(names)
	seenVolumes := map[string]bool{}
	for _, name := range names {
		svc := doc.Services[name]
		plan.services = append(plan.services, name)
		plan.unsupported = append(plan.unsupported, serviceFileNotes(name, svc)...)
		image := composeString(svc["image"])
		if image != "" {
			// Keep every service's reference: the exporter deduplicates by
			// image ID and records all refs in the manifest.
			plan.images = append(plan.images, image)
		} else if _, ok := svc["build"]; ok {
			plan.unsupported = append(plan.unsupported,
				"服务 "+name+" 使用 build 且没有 image；本包不会构建镜像")
		}
		items, _ := svc["volumes"].([]any)
		for _, raw := range items {
			plan.addVolume(name, raw, project, defs, seenVolumes)
		}
	}
	return plan, nil
}

func (p *composePlan) addVolume(service string, raw any, project string,
	defs map[string]topVolume, seenVolumes map[string]bool) {
	spec := parseVolumeSpec(raw)
	switch spec.kind {
	case volumeKindBind:
		if spec.escapes {
			p.unsupported = append(p.unsupported,
				"服务 "+service+" 的相对 bind "+spec.source+" 越过项目目录，未打包")
			return
		}
		if spec.external {
			p.unsupported = append(p.unsupported,
				"服务 "+service+" 的绝对 bind "+spec.source+" 未打包（external）")
			return
		}
		p.addBind(service, spec.source, filepath.Clean(spec.source))
	case volumeKindNamed:
		name := composeVolumeName(project, spec.source, defs)
		if seenVolumes[name] {
			return
		}
		seenVolumes[name] = true
		def := defs[spec.source]
		p.volumes = append(p.volumes, volumeRef{
			Key: spec.source, Name: name, Source: spec.source, Service: service,
			External: def.External,
		})
		if def.External {
			p.warnings = append(p.warnings,
				"服务 "+service+" 使用外部卷 "+name+"；导入时不会自动创建")
		}
	case volumeKindAnonymous:
		p.unsupported = append(p.unsupported,
			"服务 "+service+" 使用匿名卷；匿名卷需要容器 inspect 才能定位，本包未导出")
	case volumeKindUnsupported:
		p.unsupported = append(p.unsupported,
			"服务 "+service+" 的挂载类型 "+spec.detail+" 不受支持")
	}
}

// addBind records one project-relative bind. An archive prefix is a directory,
// so two binds where one path contains the other would write the same entry
// names twice and the reader could never rebuild the shorter bind's digest: the
// ancestor wins and the other one is named in unsupported. The same path twice
// is one bind and stays silent.
func (p *composePlan) addBind(service, source, key string) {
	for _, existing := range p.binds {
		if existing.Path == key {
			return
		}
	}
	kept := make([]bindRef, 0, len(p.binds)+1)
	coveredBy := ""
	for _, existing := range p.binds {
		switch {
		case bindCovers(existing.Path, key):
			coveredBy = existing.Source
			kept = append(kept, existing)
		case bindCovers(key, existing.Path):
			p.unsupported = append(p.unsupported, "服务 "+service+" 的 bind "+source+
				" 已覆盖 "+existing.Source+"，后者不再单独打包")
		default:
			kept = append(kept, existing)
		}
	}
	p.binds = kept
	if coveredBy != "" {
		p.unsupported = append(p.unsupported, "服务 "+service+" 的 bind "+source+
			" 与 "+coveredBy+" 重叠，已由 "+coveredBy+" 覆盖")
		return
	}
	p.binds = append(p.binds, bindRef{Service: service, Source: source, Path: key})
}

// bindCovers reports whether the ancestor path packs everything the descendant
// holds. Both are cleaned project-relative paths; "." is the project root.
func bindCovers(ancestor, descendant string) bool {
	return ancestor == "." || descendant == ancestor ||
		strings.HasPrefix(descendant, ancestor+"/")
}

type volumeSpec struct {
	kind      string
	source    string
	detail    string
	external  bool
	escapes   bool
	anonymous bool
}

const (
	volumeKindBind        = "bind"
	volumeKindNamed       = "named"
	volumeKindAnonymous   = "anonymous"
	volumeKindUnsupported = "unsupported"
)

// parseVolumeSpec normalizes the short and long compose volume syntaxes. A
// source beginning with "." is a project-relative bind; an absolute source is
// an external bind (never packed by default); any other bare source is a named
// volume key.
func parseVolumeSpec(raw any) volumeSpec {
	switch item := raw.(type) {
	case string:
		return parseShortVolume(item)
	case map[string]any:
		return parseLongVolume(item)
	default:
		return volumeSpec{kind: volumeKindUnsupported, detail: fmt.Sprint(raw)}
	}
}

func parseShortVolume(item string) volumeSpec {
	spec := strings.TrimSpace(item)
	parts := strings.SplitN(spec, ":", 3)
	if len(parts) < 2 {
		return volumeSpec{kind: volumeKindAnonymous}
	}
	source := strings.TrimSpace(parts[0])
	if source == "" {
		return volumeSpec{kind: volumeKindAnonymous}
	}
	return classifyVolumeSource(source)
}

func parseLongVolume(item map[string]any) volumeSpec {
	kind := strings.ToLower(composeString(item["type"]))
	source := strings.TrimSpace(composeString(item["source"]))
	if source == "" {
		return volumeSpec{kind: volumeKindAnonymous}
	}
	switch kind {
	case "bind":
		out := classifyVolumeSource(source)
		if out.kind == volumeKindNamed {
			// type: bind with a bare relative name is still a bind in compose.
			out = volumeSpec{kind: volumeKindBind, source: source}
			out.escapes = relativeEscapes(source)
		}
		return out
	case "volume":
		return classifyVolumeSource(source)
	case "":
		return classifyVolumeSource(source)
	default:
		return volumeSpec{kind: volumeKindUnsupported, detail: kind}
	}
}

func classifyVolumeSource(source string) volumeSpec {
	source = strings.TrimSpace(source)
	switch {
	case source == "":
		return volumeSpec{kind: volumeKindAnonymous}
	case strings.HasPrefix(source, "~"):
		return volumeSpec{kind: volumeKindBind, source: source, external: true}
	case filepath.IsAbs(source):
		return volumeSpec{kind: volumeKindBind, source: source, external: true}
	case strings.HasPrefix(source, "."):
		return volumeSpec{kind: volumeKindBind, source: source, escapes: relativeEscapes(source)}
	default:
		return volumeSpec{kind: volumeKindNamed, source: source}
	}
}

func relativeEscapes(source string) bool {
	if source == "" || source == "." {
		return false
	}
	clean := filepath.Clean(source)
	return clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator))
}

func parseTopVolumes(raw map[string]any) map[string]topVolume {
	out := make(map[string]topVolume, len(raw))
	for key, value := range raw {
		def := topVolume{}
		if item, ok := value.(map[string]any); ok {
			def.Name = strings.TrimSpace(composeString(item["name"]))
			def.External = composeExternal(item["external"])
		}
		out[key] = def
	}
	return out
}

func composeExternal(raw any) bool {
	switch value := raw.(type) {
	case bool:
		return value
	case map[string]any:
		return true
	case string:
		return strings.EqualFold(value, "true")
	default:
		return false
	}
}

// composeVolumeName applies compose's project prefix unless the top-level
// volume names itself. An external volume with no explicit name keeps its key,
// which is how compose resolves it.
func composeVolumeName(project, key string, defs map[string]topVolume) string {
	def := defs[key]
	if def.Name != "" {
		return def.Name
	}
	if def.External {
		return key
	}
	return project + "_" + key
}

func composeString(raw any) string {
	switch value := raw.(type) {
	case nil:
		return ""
	case string:
		return strings.TrimSpace(value)
	case fmt.Stringer:
		return strings.TrimSpace(value.String())
	default:
		return strings.TrimSpace(fmt.Sprint(value))
	}
}

// normalizeVolumeName keeps the Docker name grammar before the name is used as
// an Engine path component and in an archive file name.
func normalizeVolumeName(raw string) (string, error) {
	return dockerctl.NormalizeStorageName(raw, "存储卷名")
}
