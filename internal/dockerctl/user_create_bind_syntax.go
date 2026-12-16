package dockerctl

// Bind syntax shared by every create surface: "source:destination[:ro|:rw]",
// a relative source that cannot climb, and the small string helpers both bind
// files use. Host authorisation lives in user_create_binds.go.

import (
	"path/filepath"
	"strings"
	"unicode"
)

// normalizeBindSyntax validates "source:destination[:ro|:rw]" and returns the
// canonical spelling. Host-path authorisation happens later, on the agent.
func normalizeBindSyntax(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" || len(s) > maxMountPath || hasControl(s) {
		return "", requestInvalid("挂载格式无效")
	}
	mode := ""
	if idx := strings.LastIndex(s, ":"); idx > 0 {
		switch s[idx+1:] {
		case "ro", "rw":
			mode, s = s[idx+1:], s[:idx]
		}
	}
	parts := strings.Split(s, ":")
	if len(parts) != 2 {
		return "", requestInvalid("挂载必须是 源:容器内路径（可选 :ro）")
	}
	source, dest := strings.TrimSpace(parts[0]), strings.TrimSpace(parts[1])
	if err := checkMountPath(dest); err != nil {
		return "", err
	}
	switch {
	case strings.HasPrefix(source, "/"):
		if filepath.Clean(source) == "/" || hasDotDot(source) {
			return "", requestInvalid("挂载源路径无效")
		}
	case validRelativeBindSource(source):
	default:
		return "", requestInvalid("挂载源必须是绝对路径或相对路径")
	}
	if mode != "" {
		return source + ":" + dest + ":" + mode, nil
	}
	return source + ":" + dest, nil
}

// validRelativeBindSource accepts a relative source that cannot climb: no ".."
// component, not the root itself. A single segment ("data") is valid on
// purpose; it means <bind_root>/data.
func validRelativeBindSource(source string) bool {
	if source == "" || hasDotDot(source) {
		return false
	}
	clean := filepath.Clean(source)
	return clean != "." && clean != ".." && !strings.HasPrefix(clean, "/")
}

func checkMountPath(dest string) error {
	if !strings.HasPrefix(dest, "/") || hasDotDot(dest) || hasControl(dest) {
		return requestInvalid("容器内路径必须是绝对路径且不含 ..")
	}
	return nil
}

func hasDotDot(s string) bool {
	for _, part := range strings.Split(s, "/") {
		if part == ".." {
			return true
		}
	}
	return false
}

func hasControl(s string) bool {
	for _, r := range s {
		if unicode.IsControl(r) || r == '\uFFFD' {
			return true
		}
	}
	return false
}
