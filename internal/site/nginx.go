package site

// Parsing `nginx -T`.
//
// Nginx is the authority on what a config means, so the panel never parses the
// source files: it asks nginx for the fully expanded dump and reads that. The
// format is stable and documented in the binary's own output:
//
//	# configuration file /etc/nginx/nginx.conf:
//	...
//	# configuration file /var/lib/saopanel/site-conf/example.conf:
//	server {
//	    listen 80;
//	    server_name example.com www.example.com;
//	    root /www/example;
//	}
//
// A full nginx grammar is not needed: S1 only reads listen, server_name and
// root from top-level server blocks.

import (
	"strings"
)

const configMarker = "# configuration file "

// ParseDump turns one `nginx -T` output into the server blocks it contains.
func ParseDump(dump string) []ServerBlock {
	files := splitFiles(dump)
	out := make([]ServerBlock, 0, 8)
	for _, f := range files {
		for _, body := range serverBlocks(f.body) {
			b := ServerBlock{File: f.path}
			for _, d := range topDirectives(body) {
				switch d.name {
				case "server_name":
					b.ServerNames = splitNames(d.value)
				case "root":
					b.Root = unquote(d.value)
				case "listen":
					b.Listen = d.value
				}
			}
			if len(b.ServerNames) > 0 {
				out = append(out, b)
			}
		}
	}
	return out
}

type dumpFile struct {
	path string
	body string
}

func splitFiles(dump string) []dumpFile {
	lines := strings.Split(dump, "\n")
	var out []dumpFile
	var cur *dumpFile
	var b strings.Builder
	flush := func() {
		if cur != nil {
			cur.body = b.String()
			out = append(out, *cur)
		}
		b.Reset()
	}
	for _, line := range lines {
		if strings.HasPrefix(line, configMarker) && strings.HasSuffix(line, ":") {
			flush()
			path := strings.TrimSuffix(strings.TrimPrefix(line, configMarker), ":")
			cur = &dumpFile{path: path}
			continue
		}
		if cur != nil {
			b.WriteString(line)
			b.WriteByte('\n')
		}
	}
	flush()
	return out
}

// serverBlocks returns the text inside each `server { }`.
//
// Depth is captured per block rather than required to be zero: nginx.conf may
// carry a server directly inside its http block, and a dump of it shows that
// nesting. Missing it would make a served site look "missing" on the page.
// Blocks without a server_name are dropped by the caller, which is what keeps a
// `stream`/`mail` server from being mistaken for a web site.
func serverBlocks(body string) []string {
	var out []string
	depth := 0
	start, blockDepth := -1, 0
	for i := 0; i < len(body); i++ {
		switch body[i] {
		case '{':
			head := strings.TrimSpace(body[lastLineStart(body, i):i])
			if start < 0 && isServerHead(head) {
				start, blockDepth = i+1, depth
			}
			depth++
		case '}':
			depth--
			if start >= 0 && depth == blockDepth {
				out = append(out, body[start:i])
				start = -1
			}
			if depth < 0 {
				return out
			}
		}
	}
	return out
}

// isServerHead reports whether the text before a `{` opens a server block.
func isServerHead(head string) bool {
	return head == "server" || strings.HasSuffix(head, " server") || strings.HasPrefix(head, "server ")
}

func lastLineStart(s string, i int) int {
	j := strings.LastIndexByte(s[:i], '\n')
	return j + 1
}

type directive struct {
	name  string
	value string
}

// topDirectives reads `name value;` at brace depth zero. Nested location/if
// directives are skipped, which is what keeps a location's root from being
// mistaken for the server's.
func topDirectives(body string) []directive {
	var out []directive
	depth := 0
	start := 0
	for i := 0; i < len(body); i++ {
		switch body[i] {
		case '{':
			depth++
			start = i + 1
		case '}':
			if depth > 0 {
				depth--
			}
			start = i + 1
		case ';':
			if depth == 0 {
				stmt := strings.TrimSpace(body[start:i])
				start = i + 1
				// A comment can precede the statement on the same line.
				if j := strings.LastIndexByte(stmt, '\n'); j >= 0 {
					stmt = strings.TrimSpace(stmt[j+1:])
				}
				if strings.HasPrefix(stmt, "#") {
					continue
				}
				if f := strings.Fields(stmt); len(f) >= 2 {
					out = append(out, directive{name: f[0], value: strings.TrimSpace(stmt[len(f[0]):])})
				}
			}
		}
	}
	return out
}

func splitNames(v string) []string {
	fields := strings.Fields(v)
	out := make([]string, 0, len(fields))
	for _, f := range fields {
		if strings.HasPrefix(f, "#") {
			break
		}
		out = append(out, strings.ToLower(unquote(f)))
	}
	return out
}

func unquote(s string) string {
	s = strings.TrimSpace(s)
	if len(s) >= 2 && (s[0] == '"' && s[len(s)-1] == '"' || s[0] == '\'' && s[len(s)-1] == '\'') {
		return s[1 : len(s)-1]
	}
	return s
}
