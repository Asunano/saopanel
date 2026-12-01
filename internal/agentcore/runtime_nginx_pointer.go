package agentcore

import (
	"fmt"
	"path/filepath"

	"saopanel/pkg/protocol"
)

// pointerTarget decides where the panel's single include pointer (a symlink
// to includePath) goes, and whether the host config already reads that
// directory inside http{}.
//
// The pointer has to be read inside http{}: the body includes site files
// whose server{} blocks are legal there alone. A directory the host reads in
// the root context (Alpine's nginx package includes conf.d/*.conf before
// events{}) would evaluate the sites at root and fail nginx -t, so it is never
// used for the pointer; the first http{} include directory is used instead,
// without editing nginx.conf at all. Only when the host has no usable
// http{} include directory is the standard conf.d include inserted into
// http{} (the Debian layout), and a host that reads conf.d at root without
// any http{} include directory is a conflict: nothing is written.
func (m *nginxManager) pointerTarget(info nginxConfigInfo, confPath, prefix string) (string, bool, error) {
	pointer := m.symlinkPath
	rootPattern := coveringInclude(info.RootInclude, pointer, confPath, prefix)
	if rootPattern == "" {
		return pointer, coveringInclude(info.IncludePath, pointer, confPath, prefix) != "", nil
	}
	for _, pattern := range info.IncludePath {
		dir, ok := includePatternDir(pattern, confPath, prefix)
		if !ok {
			continue
		}
		candidate := filepath.Join(dir, "saopanel.conf")
		if includeCovers(pattern, candidate, confPath, prefix) {
			return candidate, true, nil
		}
	}
	example := filepath.Join(filepath.Dir(m.confDDir), "http.d", "*.conf")
	return "", false, &codedError{code: protocol.CodeNginxIncludeConflict,
		msg: fmt.Sprintf("宿主 nginx.conf 在 root 上下文 include 了 %s（%s），面板站点文件只能放进 http{}，"+
			"而 http{} 内没有其它 include 目录可用；请在 http{} 内增加一个 include 目录（例如 include %s;）后重新预演",
			m.confDDir, rootPattern, example)}
}
