package agentcore

import (
	"bytes"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
)

var (
	nginxConfPathRE = regexp.MustCompile(`--conf-path=([^\s]+)`)
	nginxPrefixRE   = regexp.MustCompile(`--prefix=([^\s]+)`)
	nginxVersionRE  = regexp.MustCompile(`nginx/([0-9][0-9A-Za-z.\-]*)`)
)

type nginxToken struct {
	text  string
	start int
}

type nginxConfigInfo struct {
	HTTP        bool
	HTTPBrace   int
	IncludePath []string // include patterns read directly inside the http{} block
	RootInclude []string // include patterns read in the root context
}

func nginxCompiledInfo(raw []byte) (confPath, prefix, version string) {
	text := string(raw)
	if m := nginxConfPathRE.FindStringSubmatch(text); len(m) == 2 {
		confPath = strings.Trim(m[1], "'\"")
	}
	if m := nginxPrefixRE.FindStringSubmatch(text); len(m) == 2 {
		prefix = strings.Trim(m[1], "'\"")
	}
	if m := nginxVersionRE.FindStringSubmatch(text); len(m) == 2 {
		version = m[1]
	}
	return confPath, prefix, version
}

// scanNginxConfig locates the http{} block and classifies every include by the
// context it is read in. The context decides what the included files may
// contain: Alpine's nginx package reads /etc/nginx/conf.d/*.conf in the root
// context and only http.d/*.conf inside http{}, so a directory that is fine
// for Debian's server{} files is unusable there.
func scanNginxConfig(data []byte) nginxConfigInfo {
	tokens := nginxTokens(data)
	var out nginxConfigInfo
	depth := 0
	block := ""
	for i := 0; i < len(tokens); i++ {
		switch tokens[i].text {
		case "{":
			if depth == 0 {
				block = directiveName(tokens, i)
				if block == "http" && !out.HTTP {
					out.HTTP = true
					out.HTTPBrace = tokens[i].start
				}
			}
			depth++
		case "}":
			if depth > 0 {
				depth--
				if depth == 0 {
					block = ""
				}
			}
		case "include":
			if i+1 >= len(tokens) {
				continue
			}
			switch {
			case depth == 0:
				out.RootInclude = append(out.RootInclude, tokens[i+1].text)
			case depth == 1 && block == "http":
				out.IncludePath = append(out.IncludePath, tokens[i+1].text)
			}
			i++
		}
	}
	return out
}

// directiveName is the word before an opening brace: "http", "events", ...
func directiveName(tokens []nginxToken, brace int) string {
	if brace == 0 {
		return ""
	}
	return tokens[brace-1].text
}

func nginxTokens(data []byte) []nginxToken {
	var out []nginxToken
	for i := 0; i < len(data); {
		switch data[i] {
		case ' ', '\t', '\r', '\n':
			i++
		case '#':
			for i < len(data) && data[i] != '\n' {
				i++
			}
		case '{', '}', ';':
			out = append(out, nginxToken{text: string(data[i]), start: i})
			i++
		case '\'', '"':
			start := i
			quote := data[i]
			i++
			var word strings.Builder
			for i < len(data) && data[i] != quote {
				if data[i] == '\\' && i+1 < len(data) {
					i++
				}
				word.WriteByte(data[i])
				i++
			}
			if i < len(data) {
				i++
			}
			out = append(out, nginxToken{text: word.String(), start: start})
		default:
			start := i
			for i < len(data) && !strings.ContainsRune(" \t\r\n{};#", rune(data[i])) {
				i++
			}
			out = append(out, nginxToken{text: string(data[start:i]), start: start})
		}
	}
	return out
}

func includeCovers(pattern, symlink, confPath, prefix string) bool {
	if pattern == "" {
		return false
	}
	if !filepath.IsAbs(pattern) {
		base := prefix
		if base == "" {
			base = filepath.Dir(confPath)
		}
		pattern = filepath.Join(base, pattern)
	}
	pattern = filepath.Clean(pattern)
	if pattern == filepath.Clean(symlink) {
		return true
	}
	matched, err := filepath.Match(pattern, symlink)
	return err == nil && matched
}

// includePatternDir is the directory an include pattern reads. ok is false
// for an empty pattern.
func includePatternDir(pattern, confPath, prefix string) (string, bool) {
	if pattern == "" {
		return "", false
	}
	if !filepath.IsAbs(pattern) {
		base := prefix
		if base == "" {
			base = filepath.Dir(confPath)
		}
		pattern = filepath.Join(base, pattern)
	}
	return filepath.Dir(filepath.Clean(pattern)), true
}

// coveringInclude is the first pattern that reads path, or "".
func coveringInclude(patterns []string, path, confPath, prefix string) string {
	for _, pattern := range patterns {
		if includeCovers(pattern, path, confPath, prefix) {
			return pattern
		}
	}
	return ""
}

func insertHTTPInclude(data []byte, brace int, include string) ([]byte, error) {
	if brace < 0 || brace >= len(data) || data[brace] != '{' {
		return nil, fmt.Errorf("nginx http block is invalid")
	}
	lineStart := bytes.LastIndexByte(data[:brace], '\n') + 1
	indent := leadingSpace(data[lineStart:brace])
	childIndent := indent + "    "
	pos := brace + 1
	if rel := bytes.IndexByte(data[pos:], '\n'); rel >= 0 {
		pos += rel + 1
	}
	var b strings.Builder
	prefix := data[:pos]
	if len(prefix) > 0 && prefix[len(prefix)-1] != '\n' {
		b.WriteByte('\n')
	}
	b.WriteString(childIndent)
	b.WriteString("# Managed by saopanel: include host conf.d\n")
	b.WriteString(childIndent)
	b.WriteString("include ")
	b.WriteString(include)
	b.WriteString(";\n")
	out := make([]byte, 0, len(data)+b.Len())
	out = append(out, prefix...)
	out = append(out, b.String()...)
	out = append(out, data[pos:]...)
	return out, nil
}

func leadingSpace(line []byte) string {
	i := 0
	for i < len(line) && (line[i] == ' ' || line[i] == '\t') {
		i++
	}
	return string(line[:i])
}

func lineDiff(path string, old, new []byte) string {
	if bytes.Equal(old, new) {
		return ""
	}
	oldLines := splitDiffLines(old)
	newLines := splitDiffLines(new)
	var b strings.Builder
	fmt.Fprintf(&b, "--- %s\n+++ %s\n", path, path)
	i, j := 0, 0
	for i < len(oldLines) || j < len(newLines) {
		switch {
		case i < len(oldLines) && j < len(newLines) && oldLines[i] == newLines[j]:
			i++
			j++
		case i < len(oldLines) && (j >= len(newLines) || !containsLine(newLines[j:], oldLines[i])):
			fmt.Fprintf(&b, "-%s\n", oldLines[i])
			i++
		default:
			fmt.Fprintf(&b, "+%s\n", newLines[j])
			j++
		}
	}
	return b.String()
}

func splitDiffLines(data []byte) []string {
	if len(data) == 0 {
		return nil
	}
	text := strings.TrimSuffix(string(data), "\n")
	return strings.Split(text, "\n")
}

func containsLine(lines []string, want string) bool {
	for _, line := range lines {
		if line == want {
			return true
		}
	}
	return false
}
