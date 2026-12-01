package sshdharden

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

const sshdMainConfig = "sshd_config"

// config is the read-only view the hardening plan needs. portsInIncludes is
// deliberately tracked: changing the listening port while an included file also
// declares Port would leave that port open forever, so the operation refuses
// instead of silently producing a half-controlled set.
type config struct {
	mainPath        string
	files           []string
	ports           []int
	portsInIncludes bool
	matchBlocks     int
	first           map[string]string
}

func readConfig(root string) (config, error) {
	p := &configParser{
		root:        root,
		managedPath: filepath.Join(root, "saopanel", "99-hardening.conf"),
		seen:        map[string]bool{},
		parsed:      config{mainPath: filepath.Join(root, sshdMainConfig), first: map[string]string{}},
	}
	if err := p.parseFile(p.parsed.mainPath, 0, false); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return config{}, coded("ssh_config_missing", "SSH 主配置不存在："+p.parsed.mainPath)
		}
		return config{}, err
	}
	sort.Strings(p.parsed.files)
	if len(p.parsed.ports) == 0 {
		p.parsed.ports = []int{22}
	}
	return p.parsed, nil
}

type configParser struct {
	root        string
	managedPath string
	seen        map[string]bool
	parsed      config
}

func (p *configParser) parseFile(path string, depth int, included bool) error {
	if depth > 8 {
		return fmt.Errorf("SSH Include 深度超过 8：%s", path)
	}
	clean := filepath.Clean(path)
	if p.seen[clean] {
		return nil
	}
	f, err := os.Open(clean)
	if err != nil {
		return err
	}
	defer f.Close()
	p.seen[clean] = true
	p.parsed.files = append(p.parsed.files, clean)
	return p.scan(f, depth, included)
}

func (p *configParser) scan(f *os.File, depth int, included bool) error {
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 4096), 1<<20)
	inMatch := false
	for sc.Scan() {
		fields := strings.Fields(stripComment(sc.Text()))
		if len(fields) == 0 {
			continue
		}
		key := strings.ToLower(fields[0])
		if key == "match" {
			inMatch = true
			p.parsed.matchBlocks++
			continue
		}
		if inMatch {
			continue
		}
		if key == "include" {
			p.include(fields[1:], depth)
			continue
		}
		if key == "port" {
			if included {
				p.parsed.portsInIncludes = true
			}
			for _, value := range fields[1:] {
				if port, ok := parsePort(value); ok && !hasPort(p.parsed.ports, port) {
					p.parsed.ports = append(p.parsed.ports, port)
				}
			}
			continue
		}
		if _, ok := p.parsed.first[key]; !ok {
			p.parsed.first[key] = valueOf(fields[1:])
		}
	}
	return sc.Err()
}

func (p *configParser) include(patterns []string, depth int) {
	for _, raw := range patterns {
		pattern := strings.Trim(raw, `"'`)
		if pattern == "" {
			continue
		}
		if !filepath.IsAbs(pattern) {
			pattern = filepath.Join(p.root, pattern)
		}
		matches, err := filepath.Glob(pattern)
		if err != nil {
			continue
		}
		sort.Strings(matches)
		for _, path := range matches {
			// The managed file's Port lines are ours; every other include is
			// treated as foreign and may not declare a port.
			_ = p.parseFile(path, depth+1, path != p.managedPath)
		}
	}
}

func stripComment(line string) string {
	quote := byte(0)
	for i := 0; i < len(line); i++ {
		c := line[i]
		switch {
		case quote != 0 && c == quote:
			quote = 0
		case quote == 0 && (c == '"' || c == '\''):
			quote = c
		case quote == 0 && c == '#':
			return line[:i]
		}
	}
	return line
}

func valueOf(fields []string) string {
	value := strings.Join(fields, " ")
	if len(value) >= 2 && (value[0] == '"' || value[0] == '\'') {
		if unquoted, err := strconv.Unquote(value); err == nil {
			return unquoted
		}
	}
	return value
}

func parsePort(value string) (int, bool) {
	n, err := strconv.Atoi(strings.TrimSpace(value))
	if err != nil || n < 1 || n > 65535 {
		return 0, false
	}
	return n, true
}

func hasPort(ports []int, want int) bool {
	for _, port := range ports {
		if port == want {
			return true
		}
	}
	return false
}

// effective is the subset of `sshd -T` the verifier compares. The command's
// output is the authority: a managed file that is syntactically valid but not
// effective is a failed apply, not a success with a warning.
type effective struct {
	ports  []int
	values map[string]string
}

func parseEffective(out string) effective {
	got := effective{values: map[string]string{}}
	sc := bufio.NewScanner(strings.NewReader(out))
	sc.Buffer(make([]byte, 4096), 1<<20)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		key, value, ok := strings.Cut(line, " ")
		if !ok {
			continue
		}
		key = strings.ToLower(key)
		value = strings.TrimSpace(value)
		if key == "port" {
			if port, ok := parsePort(value); ok && !hasPort(got.ports, port) {
				got.ports = append(got.ports, port)
			}
			continue
		}
		if _, exists := got.values[key]; !exists {
			got.values[key] = strings.ToLower(value)
		}
	}
	return got
}
