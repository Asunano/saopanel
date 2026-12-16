package cron

// Task parameter validation for the four scheduled-task types.
//
// The rules live here because the store, the assistant's tools and the job
// child must agree; a rule enforced in one place is one the other two bypass.
//
// Nothing here resolves DNS. The static check refuses a literal loopback or
// link-local address, and the child re-checks every address it actually dials;
// that pair is what makes the URL task resistant to a rebinding record without
// making a save depend on the panel's resolver.

import (
	"fmt"
	"net/netip"
	"net/url"
	"path/filepath"
	"regexp"
	"strings"

	"saopanel/pkg/protocol"
)

// TaskType is what a row runs.
type TaskType string

const (
	TypeShell          TaskType = "shell"
	TypeBackup         TaskType = "backup"
	TypeURL            TaskType = "url"
	TypeLog            TaskType = "log"
	TypeDatabaseBackup TaskType = "database_backup"
)

// Params is the typed params object; it is the wire payload as well.
type Params = protocol.CronTask

// TaskTypes is the closed set the form and the tools advertise.
var TaskTypes = []TaskType{TypeShell, TypeBackup, TypeURL, TypeLog, TypeDatabaseBackup}

// DefaultKeep is how many backup archives a new task retains.
const DefaultKeep = 7

var safePrefix = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,39}$`)

// NormalizeParams fills defaults and validates one type's fields. The caller
// owns the task-level fields (expr, timeout, run_as).
func NormalizeParams(p Params) (Params, error) {
	p.Type = strings.TrimSpace(p.Type)
	if p.Type == "" {
		p.Type = string(TypeShell)
	}
	p.LogRoots = nil
	switch TaskType(p.Type) {
	case TypeShell:
		return Params{Type: p.Type}, nil
	case TypeBackup:
		return normalizeBackup(p)
	case TypeURL:
		return normalizeURL(p)
	case TypeLog:
		return normalizeLog(p)
	case TypeDatabaseBackup:
		return normalizeDatabaseBackup(p)
	default:
		return Params{}, fmt.Errorf("type must be shell, backup, url, log or database_backup")
	}
}

func normalizeBackup(p Params) (Params, error) {
	src, err := absolutePath("source", p.Source)
	if err != nil {
		return Params{}, err
	}
	dest, err := absolutePath("dest", p.Dest)
	if err != nil {
		return Params{}, err
	}
	if src == dest {
		return Params{}, fmt.Errorf("backup dest must differ from source")
	}
	if isFilesystemRoot(src) || isFilesystemRoot(dest) {
		return Params{}, fmt.Errorf("backup source and dest must not be the filesystem root")
	}
	if within(dest, src) {
		return Params{}, fmt.Errorf("backup dest must not be inside source")
	}
	// A symlink can make the lexical answer wrong. Resolve both when they
	// exist and refuse the same nested shape again.
	realSrc := src
	if resolved, err := filepath.EvalSymlinks(src); err == nil {
		realSrc = resolved
	}
	realDest := dest
	if resolved, err := filepath.EvalSymlinks(dest); err == nil {
		realDest = resolved
	}
	if within(realDest, realSrc) {
		return Params{}, fmt.Errorf("backup dest resolves inside source")
	}
	if p.Keep == 0 {
		p.Keep = DefaultKeep
	}
	if p.Keep < 1 || p.Keep > 30 {
		return Params{}, fmt.Errorf("keep must be 1..30")
	}
	p.Prefix = strings.TrimSpace(p.Prefix)
	if p.Prefix == "" {
		p.Prefix = filepath.Base(src)
	}
	if !safePrefix.MatchString(p.Prefix) {
		return Params{}, fmt.Errorf("prefix must be 1-40 letters, digits, dot, dash or underscore")
	}
	p.Source, p.Dest = src, dest
	return Params{Type: p.Type, Source: src, Dest: dest, Keep: p.Keep, Prefix: p.Prefix}, nil
}

func isFilesystemRoot(path string) bool {
	return filepath.Clean(path) == filepath.VolumeName(path)+string(filepath.Separator)
}

func normalizeURL(p Params) (Params, error) {
	raw := strings.TrimSpace(p.URL)
	if err := CheckHTTPURL(raw, p.AllowPrivate); err != nil {
		return Params{}, err
	}
	p.Method = strings.ToUpper(strings.TrimSpace(p.Method))
	if p.Method == "" {
		p.Method = "GET"
	}
	switch p.Method {
	case "GET", "HEAD", "POST":
	default:
		return Params{}, fmt.Errorf("method must be GET, HEAD or POST")
	}
	if len(p.Body) > 8192 {
		return Params{}, fmt.Errorf("body is longer than 8192 bytes")
	}
	if p.Method != "POST" && p.Body != "" {
		return Params{}, fmt.Errorf("body is only sent with POST")
	}
	if p.ExpectStatus == 0 {
		p.ExpectStatus = 200
	}
	if p.ExpectStatus < 100 || p.ExpectStatus > 599 {
		return Params{}, fmt.Errorf("expect_status must be 100..599")
	}
	if len(p.ExpectContains) > 512 {
		return Params{}, fmt.Errorf("expect_contains is longer than 512 bytes")
	}
	if err := checkHeaders(p.Headers); err != nil {
		return Params{}, err
	}
	p.URL = raw
	return Params{Type: p.Type, URL: raw, Method: p.Method, Headers: p.Headers,
		Body: p.Body, ExpectStatus: p.ExpectStatus, ExpectContains: p.ExpectContains,
		AllowPrivate: p.AllowPrivate}, nil
}

func normalizeLog(p Params) (Params, error) {
	// Root membership is checked by the module, which knows the panel's layout.
	// This package stays free of host paths so it can be tested anywhere.
	return NormalizeLogParams(p, nil)
}

// NormalizeLogParams validates a log task against an explicit root set. The
// panel passes its own layout; the child passes the roots the panel sent, so a
// mismatch between the two processes cannot widen the delete scope.
func NormalizeLogParams(p Params, roots []string) (Params, error) {
	path, err := absolutePath("path", p.Path)
	if err != nil {
		return Params{}, err
	}
	if len(roots) > 0 {
		if err := CheckLogPath(path, roots); err != nil {
			return Params{}, err
		}
	}
	p.Pattern = strings.TrimSpace(p.Pattern)
	if p.Pattern == "" {
		return Params{}, fmt.Errorf("pattern is required")
	}
	if strings.ContainsAny(p.Pattern, `/\`) || p.Pattern == "." || p.Pattern == ".." {
		return Params{}, fmt.Errorf("pattern is a file name glob, not a path")
	}
	if _, err := filepath.Match(p.Pattern, "probe"); err != nil {
		return Params{}, fmt.Errorf("pattern is not a valid glob: %v", err)
	}
	if p.OlderThanDays == 0 {
		p.OlderThanDays = 30
	}
	if p.OlderThanDays < 1 || p.OlderThanDays > 3650 {
		return Params{}, fmt.Errorf("older_than_days must be 1..3650")
	}
	return Params{Type: p.Type, Path: path, Pattern: p.Pattern,
		OlderThanDays: p.OlderThanDays, Recursive: p.Recursive, DryRun: p.DryRun}, nil
}

func absolutePath(field, raw string) (string, error) {
	value := strings.TrimSpace(raw)
	if value == "" {
		return "", fmt.Errorf("%s is required", field)
	}
	if strings.ContainsRune(value, 0) {
		return "", fmt.Errorf("%s contains a NUL", field)
	}
	if !filepath.IsAbs(value) {
		return "", fmt.Errorf("%s must be an absolute path", field)
	}
	return filepath.Clean(value), nil
}

// LogRoots is where a log-cleanup task may delete: the panel's own log tree
// plus the host's system log tree. The caller supplies its layout's log dir.
func LogRoots(panelLogDir string) []string {
	if panelLogDir == "" {
		return []string{"/var/log"}
	}
	return []string{panelLogDir, "/var/log"}
}

// CheckLogPath enforces the roots lexically and again after resolving symlinks,
// so a symlinked directory cannot walk the task outside them.
func CheckLogPath(path string, roots []string) error {
	clean, err := absolutePath("path", path)
	if err != nil {
		return err
	}
	if !underAny(clean, roots) {
		return fmt.Errorf("path must be under %s", strings.Join(roots, " or "))
	}
	if resolved, err := filepath.EvalSymlinks(clean); err == nil && !underAny(resolved, roots) {
		return fmt.Errorf("path resolves outside the allowed log roots")
	}
	return nil
}

// CheckHTTPURL is the static half of the SSRF guard: scheme, userinfo, host
// shape and literal address class. DNS is re-checked on every dial.
func CheckHTTPURL(raw string, allowPrivate bool) error {
	if strings.TrimSpace(raw) == "" {
		return fmt.Errorf("url is required")
	}
	u, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("url does not parse: %v", err)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return fmt.Errorf("url scheme must be http or https")
	}
	if u.User != nil {
		return fmt.Errorf("url must not carry userinfo")
	}
	host := strings.ToLower(u.Hostname())
	if host == "" {
		return fmt.Errorf("url needs a host")
	}
	if isMetadataHost(host) {
		return fmt.Errorf("url points at a metadata endpoint, which is forbidden")
	}
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		if !allowPrivate {
			return fmt.Errorf("url points at loopback; enable allow_private to permit it")
		}
		return nil
	}
	if ip, err := netip.ParseAddr(host); err == nil {
		if err := CheckIP(ip, allowPrivate); err != nil {
			return err
		}
	} else if numericHost(host) {
		// 127.1 is loopback to every resolver that matters, but netip refuses to
		// parse it. Treat a digits-and-dots host as an address that must parse.
		return fmt.Errorf("url host %q is numeric but not a valid IP address", host)
	}
	return nil
}

func numericHost(host string) bool {
	seenDot := false
	for i := 0; i < len(host); i++ {
		switch {
		case host[i] == '.':
			seenDot = true
		case host[i] >= '0' && host[i] <= '9':
		default:
			return false
		}
	}
	return seenDot
}

// CheckIP refuses an address the task may not reach.
func CheckIP(ip netip.Addr, allowPrivate bool) error {
	ip = ip.Unmap()
	if isMetadataIP(ip) {
		return fmt.Errorf("address %s is a metadata endpoint, which is forbidden", ip)
	}
	if ip.IsUnspecified() || ip.IsMulticast() {
		return fmt.Errorf("address %s is not a unicast destination", ip)
	}
	if allowPrivate {
		return nil
	}
	if ip.IsLoopback() {
		return fmt.Errorf("address %s is loopback; enable allow_private to permit it", ip)
	}
	if ip.IsPrivate() {
		return fmt.Errorf("address %s is private; enable allow_private to permit it", ip)
	}
	if ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() {
		return fmt.Errorf("address %s is link-local; enable allow_private to permit it", ip)
	}
	for _, prefix := range blockedPrefixes {
		if prefix.Contains(ip) {
			return fmt.Errorf("address %s is in reserved space", ip)
		}
	}
	return nil
}

var blockedPrefixes = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),
	netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("192.0.0.0/24"),
	netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("240.0.0.0/4"),
}

func isMetadataHost(host string) bool {
	switch host {
	case "metadata.google.internal", "metadata.goog":
		return true
	}
	return false
}

func isMetadataIP(ip netip.Addr) bool {
	// AWS/GCP/Azure classic, GCP IPv6, Alibaba Cloud, ECS task metadata.
	for _, raw := range []string{"169.254.169.254", "fd00:ec2::254", "100.100.100.200", "169.254.170.2"} {
		if ip == netip.MustParseAddr(raw) {
			return true
		}
	}
	return false
}

func underAny(path string, roots []string) bool {
	for _, root := range roots {
		if within(path, filepath.Clean(root)) {
			return true
		}
	}
	return false
}

// within reports whether path is root or below it.
func within(path, root string) bool {
	rel, err := filepath.Rel(root, path)
	if err != nil {
		return false
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)))
}

func checkHeaders(headers map[string]string) error {
	if len(headers) > 20 {
		return fmt.Errorf("at most 20 headers are allowed")
	}
	for name, value := range headers {
		if !validHeaderName(name) {
			return fmt.Errorf("header name %q is invalid", name)
		}
		switch strings.ToLower(name) {
		case "host", "content-length", "transfer-encoding":
			return fmt.Errorf("header %s cannot be set by a task", name)
		}
		if len(value) > 1024 || strings.ContainsAny(value, "\r\n") {
			return fmt.Errorf("header %s has an invalid value", name)
		}
	}
	return nil
}

func validHeaderName(name string) bool {
	if name == "" {
		return false
	}
	for i := 0; i < len(name); i++ {
		c := name[i]
		if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' {
			continue
		}
		if strings.IndexByte("!#$%&'*+-.^_`|~", c) >= 0 {
			continue
		}
		return false
	}
	return true
}
