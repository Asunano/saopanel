package dockerbackup

// The compose files a project references but a bundle does not carry. They are
// named in the manifest's unsupported list instead of being packed: a secret
// file must never be copied into an archive the operator did not ask for.

import (
	"path/filepath"
	"strings"
)

// serviceFileNotes names the files a service reads that the bundle does not
// carry: env_file and an extends file. The project .env is packed as a side
// file, so only the other spellings are reported.
func serviceFileNotes(service string, svc map[string]any) []string {
	var out []string
	for _, raw := range stringList(svc["env_file"]) {
		if filepath.Clean(raw) != dotEnvFile {
			out = append(out, "服务 "+service+" 的 env_file "+raw+" 未打包，恢复后需手动提供")
		}
	}
	if extends, ok := svc["extends"].(map[string]any); ok {
		if file := composeString(extends["file"]); file != "" {
			out = append(out, "服务 "+service+" 的 extends 文件 "+file+" 未打包，恢复后需手动提供")
		}
	}
	return out
}

// unpackedFileNotes names the top-level configs and secrets entries that read a
// file. A secret file is never packed.
func unpackedFileNotes(defs map[string]any, kind string, secret bool) []string {
	var out []string
	for _, key := range sortedKeys(defs) {
		item, ok := defs[key].(map[string]any)
		if !ok {
			continue
		}
		file := composeString(item["file"])
		if file == "" {
			continue
		}
		note := kind + " " + key + " 引用的文件 " + file + " 未打包，恢复后需手动提供"
		if secret {
			note += "（可能含明文凭据）"
		}
		out = append(out, note)
	}
	return out
}

// includeNotes names the compose files a top-level include pulls in.
func includeNotes(raw []any) []string {
	var out []string
	for _, item := range raw {
		path := ""
		switch entry := item.(type) {
		case string:
			path = strings.TrimSpace(entry)
		case map[string]any:
			path = composeString(entry["path"])
		}
		if path != "" {
			out = append(out, "include 引用的 compose 文件 "+path+" 未打包，恢复后需手动提供")
		}
	}
	return out
}

// stringList reads a compose field that is one string, a list of strings or a
// list of mappings with a path, and drops the empty entries.
func stringList(raw any) []string {
	var out []string
	switch value := raw.(type) {
	case string:
		out = append(out, strings.TrimSpace(value))
	case []any:
		for _, item := range value {
			switch entry := item.(type) {
			case string:
				out = append(out, strings.TrimSpace(entry))
			case map[string]any:
				out = append(out, composeString(entry["path"]))
			}
		}
	}
	kept := out[:0]
	for _, item := range out {
		if item != "" {
			kept = append(kept, item)
		}
	}
	return kept
}
