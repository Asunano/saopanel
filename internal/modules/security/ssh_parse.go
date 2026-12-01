package security

// The parser is deliberately small, but it handles the three ways a grep gets
// sshd_config wrong: comments, Include order and Match blocks.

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

type sshEntry struct {
	key    string
	value  string
	source string
}

type sshConfig struct {
	entries     []sshEntry
	files       []string
	includes    []string
	matchBlocks int
	warnings    []string
}

type sshParser struct {
	root   string
	config sshConfig
	seen   map[string]bool
}

func parseSSHConfig(root string) (sshConfig, error) {
	p := &sshParser{root: root, seen: map[string]bool{}}
	path := filepath.Join(root, sshDefaultConfig)
	if err := p.parseFile(path, 0); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return sshConfig{}, fmt.Errorf("%s 不存在", path)
		}
		return sshConfig{}, err
	}
	sort.Strings(p.config.files)
	return p.config, nil
}

func (p *sshParser) parseFile(path string, depth int) error {
	clean := filepath.Clean(path)
	if depth > 8 {
		p.config.warnings = append(p.config.warnings, "Include 深度超过 8，已停止："+clean)
		return nil
	}
	if p.seen[clean] {
		return nil
	}
	f, err := os.Open(clean)
	if err != nil {
		return err
	}
	defer f.Close()
	p.seen[clean] = true
	p.config.files = append(p.config.files, clean)
	return p.scan(f, depth)
}

func (p *sshParser) scan(f *os.File, depth int) error {
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 4096), 1<<20)
	inMatch := false
	for scanner.Scan() {
		fields := strings.Fields(stripSSHComment(scanner.Text()))
		if len(fields) == 0 {
			continue
		}
		key := strings.ToLower(fields[0])
		if key == "match" {
			inMatch = true
			p.config.matchBlocks++
			continue
		}
		if inMatch {
			continue
		}
		if key == "include" {
			p.include(fields[1:], depth)
			continue
		}
		p.config.entries = append(p.config.entries, sshEntry{
			key: key, value: sshValue(fields[1:]),
		})
	}
	return scanner.Err()
}

func (p *sshParser) include(patterns []string, depth int) {
	for _, pattern := range patterns {
		for _, path := range expandInclude(p.root, pattern) {
			p.config.includes = append(p.config.includes, path)
			if err := p.parseFile(path, depth+1); err != nil {
				p.config.warnings = append(p.config.warnings, "Include 读取失败："+path)
			}
		}
	}
}

func expandInclude(root, pattern string) []string {
	pattern = strings.Trim(pattern, `"'`)
	if pattern == "" {
		return nil
	}
	if !filepath.IsAbs(pattern) {
		pattern = filepath.Join(root, pattern)
	}
	matches, err := filepath.Glob(pattern)
	if err != nil {
		return nil
	}
	sort.Strings(matches)
	return matches
}

// stripSSHComment removes a # comment while respecting a quoted value. A value
// such as "key # inside" must not be truncated at the first hash.
func stripSSHComment(line string) string {
	quote := rune(0)
	for i, r := range line {
		switch {
		case quote != 0 && r == quote:
			quote = 0
		case quote == 0 && (r == '"' || r == '\''):
			quote = r
		case quote == 0 && r == '#':
			return line[:i]
		}
	}
	return line
}

func sshValue(fields []string) string {
	if len(fields) == 0 {
		return ""
	}
	value := strings.Join(fields, " ")
	if len(value) >= 2 && (value[0] == '"' || value[0] == '\'') {
		if unquoted, err := strconv.Unquote(value); err == nil {
			return unquoted
		}
	}
	return value
}
