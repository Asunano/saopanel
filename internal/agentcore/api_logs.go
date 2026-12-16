package agentcore

// Read-only log sources for the P2a agent API. The client names a registered
// source id; it never names a path. Sources are rebuilt on every request from
// two fixed directories below the data root, so a file must be a regular
// *.log entry in one of them to be readable at all.
//
// There is no journal source in P2a: a container has no /run/systemd/system,
// and declaring a source that can never be read only produces a dead page.

import (
	"errors"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"saopanel/internal/core/policy"
	"saopanel/internal/paths"
	"saopanel/pkg/agentapi"
)

const (
	apiPathLogsSources = "/v1/logs/sources"
	apiPathLogsTail    = "/v1/logs/tail"
	apiPathLogsQuery   = "/v1/logs/query"
	apiPathLogsSummary = "/v1/logs/summary"
	apiPathLogsErrors  = "/v1/logs/errors"

	logSourceKindFile = "file"
)

// logSource is the internal registration. path is deliberately unexported and
// never serialised: the wire type carries only id/kind/title plus the site
// metadata. siteID and stream are empty for a source whose name does not encode
// them, including every app log.
type logSource struct {
	id     string
	kind   string
	title  string
	siteID string
	stream string
	path   string
}

// handleLogSources answers GET /v1/logs/sources.
func (s *APIServer) handleLogSources(w http.ResponseWriter, _ *http.Request, rid string) {
	if !s.logsAPIWired(w, rid) {
		return
	}
	sources := s.scanLogSources()
	out := make([]agentapi.LogSource, 0, len(sources))
	for _, src := range sources {
		out = append(out, agentapi.LogSource{
			ID: src.id, Kind: src.kind, Title: src.title,
			SiteID: src.siteID, Stream: src.stream,
		})
	}
	writeAPIJSON(w, http.StatusOK, agentapi.Envelope{
		OK: true, Data: agentapi.LogSources{Sources: out}, RequestID: rid,
	})
}

// handleLogTail answers GET /v1/logs/tail?source=&lines=. The read is bounded:
// only the last `lines` lines are collected from a backwards chunk scan.
func (s *APIServer) handleLogTail(w http.ResponseWriter, r *http.Request, rid string) {
	if !s.logsAPIWired(w, rid) {
		return
	}
	src, ok := s.pickLogSource(w, r, rid)
	if !ok {
		return
	}
	lines, size, err := s.readLogTail(src, logLinesArg(r))
	if err != nil {
		writeLogReadError(w, err, rid)
		return
	}
	writeAPIJSON(w, http.StatusOK, agentapi.Envelope{
		OK: true,
		Data: agentapi.LogTail{
			Source: src.id, Lines: lines, Count: len(lines), Size: size,
		},
		RequestID: rid,
	})
}

// handleLogQuery answers GET /v1/logs/query?source=&grep=&lines=. The filter is
// a case-sensitive substring over the same bounded tail window as /tail; P2a
// does not parse `since`.
func (s *APIServer) handleLogQuery(w http.ResponseWriter, r *http.Request, rid string) {
	if !s.logsAPIWired(w, rid) {
		return
	}
	src, ok := s.pickLogSource(w, r, rid)
	if !ok {
		return
	}
	grep := r.URL.Query().Get("grep")
	lines, size, err := s.readLogTail(src, logLinesArg(r))
	if err != nil {
		writeLogReadError(w, err, rid)
		return
	}
	filtered := make([]string, 0, len(lines))
	for _, line := range lines {
		if strings.Contains(line, grep) {
			filtered = append(filtered, line)
		}
	}
	writeAPIJSON(w, http.StatusOK, agentapi.Envelope{
		OK: true,
		Data: agentapi.LogQuery{
			Source: src.id, Grep: grep, Lines: filtered, Count: len(filtered), Size: size,
		},
		RequestID: rid,
	})
}

// logsAPIWired is the same fail-closed gate as files: without a policy there is
// no data root, so there is no registered directory to scan.
func (s *APIServer) logsAPIWired(w http.ResponseWriter, rid string) bool {
	if s.pol != nil {
		return true
	}
	writeAPIError(w, http.StatusServiceUnavailable, "unavailable",
		"log API is not wired to a data root", rid)
	return false
}

// pickLogSource validates the source id by exact lookup. Unknown and empty ids
// are the same 404: the caller learns nothing about the filesystem, and an id
// is never interpreted as a path.
func (s *APIServer) pickLogSource(w http.ResponseWriter, r *http.Request, rid string) (logSource, bool) {
	id := r.URL.Query().Get("source")
	if id == "" {
		writeLogSourceNotFound(w, rid)
		return logSource{}, false
	}
	sources := s.scanLogSources()
	for _, src := range sources {
		if src.id == id {
			return src, true
		}
	}
	writeLogSourceNotFound(w, rid)
	return logSource{}, false
}

// scanLogSources builds the fixed registry: <root>/log/sites/*.log and
// <root>/log/apps/*.log. Dot names, directories and symlinks are skipped, so a
// symlink cannot turn a registered id into a read outside the log slot.
func (s *APIServer) scanLogSources() []logSource {
	if s.pol == nil {
		return nil
	}
	layout := paths.Under(s.agent.opts.Root)
	sites := scanLogDir(layout.SiteLogs(), "site", true)
	apps := scanLogDir(filepath.Join(layout.Log(), "apps"), "app", false)
	out := append(sites, apps...)
	sort.Slice(out, func(i, j int) bool { return out[i].id < out[j].id })
	return out
}

// scanLogDir lists the regular *.log entries of one log slot. siteLogs marks the
// site slot, whose <site>.access.log / <site>.error.log names also encode the
// site id and stream the site log page filters on.
func scanLogDir(dir, prefix string, siteLogs bool) []logSource {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	out := make([]logSource, 0, len(entries))
	for _, entry := range entries {
		name := entry.Name()
		if strings.HasPrefix(name, ".") || !strings.HasSuffix(name, ".log") {
			continue
		}
		info, err := entry.Info()
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		src := logSource{
			id: prefix + ":" + name, kind: logSourceKindFile,
			title: name, path: filepath.Join(dir, name),
		}
		if siteLogs {
			src.siteID, src.stream = siteLogName(name)
		}
		out = append(out, src)
	}
	return out
}

// siteLogName splits a site log name into its site id and stream: nginx writes
// <site>.access.log and <site>.error.log. Any other name (plain.log) has no
// site metadata, and an empty stem would name a site called "", so both stay
// empty: the file is still listed, just not attributed to a site.
func siteLogName(name string) (siteID, stream string) {
	for _, suffix := range []struct{ name, stream string }{
		{".access.log", "access"},
		{".error.log", "error"},
	} {
		stem, ok := strings.CutSuffix(name, suffix.name)
		if ok && stem != "" {
			return stem, suffix.stream
		}
	}
	return "", ""
}

// readLogTail opens a registered source through the policy and tails it. It
// never reads the whole file and never returns an OS error message upward.
func (s *APIServer) readLogTail(src logSource, n int) ([]string, int64, error) {
	d := s.pol.Decide(src.path, policy.ModeRead)
	if !d.Allowed {
		return nil, 0, &policy.DeniedError{Path: d.Path, Reason: d.Reason, Zone: d.Zone}
	}
	// Reject a non-regular leaf before open; a FIFO would block the handler.
	info, err := os.Lstat(d.Path)
	if err != nil {
		return nil, 0, err
	}
	if !info.Mode().IsRegular() {
		return nil, 0, errLogSourceNotFile
	}
	f, err := s.pol.Open(src.path, policy.ModeRead)
	if err != nil {
		return nil, 0, err
	}
	defer f.Close()
	lines, size, err := tailFile(f, n)
	if err != nil {
		return nil, 0, err
	}
	if lines == nil {
		lines = []string{}
	}
	return lines, size, nil
}

var errLogSourceNotFile = errors.New("log source is not a regular file")

func logLinesArg(r *http.Request) int {
	n, err := strconv.Atoi(r.URL.Query().Get("lines"))
	if err != nil || n <= 0 {
		return logTailDefaultLines
	}
	if n > logTailMaxLines {
		return logTailMaxLines
	}
	return n
}

func writeLogSourceNotFound(w http.ResponseWriter, rid string) {
	writeAPIError(w, http.StatusNotFound, "log_source_not_found",
		"log source is not registered", rid)
}

// writeLogReadError maps a failed registered read to 403/404. It never emits a
// 500 and never echoes the absolute path or the OS message.
func writeLogReadError(w http.ResponseWriter, err error, rid string) {
	var denied *policy.DeniedError
	switch {
	case errors.Is(err, errLogSourceNotFile):
		writeLogSourceNotFound(w, rid)
	case errors.As(err, &denied):
		writePolicyDenied(w, rid, denied.Reason)
	case errors.Is(err, fs.ErrNotExist):
		writeLogSourceNotFound(w, rid)
	case errors.Is(err, fs.ErrPermission):
		writeAPIError(w, http.StatusForbidden, "path_denied", "log source cannot be read", rid)
	default:
		writeAPIError(w, http.StatusForbidden, "path_denied", "log source cannot be read", rid)
	}
}
