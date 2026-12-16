package agentcore

// Summary and error analytics over one registered log source. Both endpoints
// reuse the same bounded tail as /v1/logs/tail: at most 2000 lines read
// backwards, never the whole file. Aggregation is in memory and bounded too,
// so one noisy window cannot turn into an unbounded map or response.
//
// This began as a copy of the panel log module's analytics; P7-3 deleted that
// module, so this is now the only implementation. Lint-arch rule 5 still keeps
// agentcore out of internal/modules, and the aggregation is small enough to own
// outright.

import (
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"saopanel/pkg/agentapi"
)

const (
	// logSummaryDefaultWindow is the byte window reported by a summary when the
	// client sends none. It is a display field: the reader is bounded by lines,
	// so the window never causes a whole-file read.
	logSummaryDefaultWindow = 4 << 20
	logSummaryMaxWindow     = 8 << 20
	logSummaryTopN          = 20
	logSummaryMaxKeys       = 256
	logSummaryMaxHours      = 24
	logErrorTopN            = 20
	logFingerprintMax       = 160
)

// nginx's default combined access format: remote_addr, time_local, request,
// status, body_bytes_sent, referer, user_agent.
var logAccessLine = regexp.MustCompile(
	`^(\S+) \S+ \S+ \[([^\]]+)\] "([^"]*)" (\d{3}) (\d+|-) "([^"]*)" "([^"]*)"`)

// routeLogAnalytics dispatches the two analytics GETs from the file/log
// dispatcher's default branch. It reports false for every other path so that
// dispatcher keeps its existing 404 behaviour.
func (s *APIServer) routeLogAnalytics(w http.ResponseWriter, r *http.Request, rid string) bool {
	switch r.URL.Path {
	case apiPathLogsSummary, apiPathLogsErrors:
		if !requireGET(w, r, rid) {
			return true
		}
		if r.URL.Path == apiPathLogsSummary {
			s.handleLogSummary(w, r, rid)
		} else {
			s.handleLogErrors(w, r, rid)
		}
		return true
	}
	return false
}

// handleLogSummary answers GET /v1/logs/summary?source=&window=. window is
// echoed back (0 means the default) and only bounds the reported descriptor;
// the read itself is the same line-bounded tail as the other log endpoints.
func (s *APIServer) handleLogSummary(w http.ResponseWriter, r *http.Request, rid string) {
	if !s.logsAPIWired(w, rid) {
		return
	}
	src, ok := s.pickLogSource(w, r, rid)
	if !ok {
		return
	}
	if src.kind != logSourceKindFile {
		writeAPIError(w, http.StatusUnprocessableEntity, "not_file",
			"summary requires a file source", rid)
		return
	}
	lines, _, err := s.readLogTail(src, logTailMaxLines)
	if err != nil {
		writeLogReadError(w, err, rid)
		return
	}
	b := newLogSummaryBuilder(src.id, logSummaryWindow(r))
	for _, line := range lines {
		b.add(line)
	}
	writeAPIJSON(w, http.StatusOK, agentapi.Envelope{
		OK: true, Data: b.finish(len(lines)), RequestID: rid,
	})
}

// logSummaryWindow parses ?window=. It is an echo field, not a read bound: an
// absent, empty or invalid value falls back to the default instead of failing
// the page, and a huge value is clamped to the published maximum.
func logSummaryWindow(r *http.Request) int64 {
	n, err := strconv.ParseInt(strings.TrimSpace(r.URL.Query().Get("window")), 10, 64)
	if err != nil || n <= 0 {
		return logSummaryDefaultWindow
	}
	if n > logSummaryMaxWindow {
		return logSummaryMaxWindow
	}
	return n
}

type logSummaryBuilder struct {
	out   agentapi.LogSummary
	urls  *logBoundedCounter
	ips   *logBoundedCounter
	uas   *logBoundedCounter
	hours map[string]*agentapi.LogHour
	order []string
}

func newLogSummaryBuilder(source string, window int64) *logSummaryBuilder {
	return &logSummaryBuilder{
		out:   agentapi.LogSummary{Source: source, Window: window, Status: map[string]int{}},
		urls:  newLogBoundedCounter(logSummaryMaxKeys),
		ips:   newLogBoundedCounter(logSummaryMaxKeys),
		uas:   newLogBoundedCounter(logSummaryMaxKeys),
		hours: map[string]*agentapi.LogHour{},
	}
}

// add parses one combined access line. Unparseable lines still count toward
// Lines, but they do not invent status codes, URLs or hours.
func (b *logSummaryBuilder) add(line string) {
	m := logAccessLine.FindStringSubmatch(line)
	if m == nil {
		return
	}
	ip, stamp, request, status, bytesText, ua := m[1], m[2], m[3], m[4], m[5], m[7]
	b.out.Status[status]++
	b.ips.add(ip)
	b.uas.add(ua)
	if path := logRequestPath(request); path != "" {
		b.urls.add(path)
	}
	bytes, _ := strconv.ParseInt(bytesText, 10, 64)
	b.addHour(logAccessHour(stamp), bytes)
}

func (b *logSummaryBuilder) addHour(hour string, bytes int64) {
	h := b.hours[hour]
	if h == nil {
		if len(b.hours) >= logSummaryMaxHours {
			delete(b.hours, b.order[0])
			b.order = b.order[1:]
		}
		h = &agentapi.LogHour{Hour: hour}
		b.hours[hour] = h
		b.order = append(b.order, hour)
	}
	h.Requests++
	h.Bytes += bytes
}

func (b *logSummaryBuilder) finish(lines int) agentapi.LogSummary {
	b.out.Lines = lines
	b.out.TopURLs = b.urls.top(logSummaryTopN)
	b.out.TopIPs = b.ips.top(logSummaryTopN)
	b.out.UserAgents = b.uas.top(logSummaryTopN)
	b.out.Hours = make([]agentapi.LogHour, 0, len(b.hours))
	for _, h := range b.hours {
		b.out.Hours = append(b.out.Hours, *h)
	}
	sort.Slice(b.out.Hours, func(i, j int) bool {
		if b.out.Hours[i].Hour == "unknown" {
			return false
		}
		if b.out.Hours[j].Hour == "unknown" {
			return true
		}
		return b.out.Hours[i].Hour < b.out.Hours[j].Hour
	})
	return b.out
}

// logAccessHour converts nginx's time_local into a UTC hour key. A malformed
// stamp is kept as one "unknown" bucket rather than dropping the request.
func logAccessHour(stamp string) string {
	t, err := time.Parse("02/Jan/2006:15:04:05 -0700", stamp)
	if err != nil {
		return "unknown"
	}
	return t.UTC().Format("2006-01-02T15:00Z")
}

// logRequestPath keeps the path of the request target and drops the query: the
// summary ranks pages, not individual query strings.
func logRequestPath(request string) string {
	fields := strings.Fields(request)
	if len(fields) < 2 {
		return ""
	}
	raw := fields[1]
	if u, err := url.Parse(raw); err == nil && u.Path != "" {
		return u.Path
	}
	if i := strings.IndexByte(raw, '?'); i >= 0 {
		return raw[:i]
	}
	return raw
}

// logBoundedCounter is Misra-Gries style: once the table is full, every key is
// decremented and the weakest are dropped before a new key is admitted. The
// exact counts of the heavy hitters survive; a long tail is allowed to decay.
type logBoundedCounter struct {
	capacity int
	counts   map[string]int
}

func newLogBoundedCounter(capacity int) *logBoundedCounter {
	return &logBoundedCounter{capacity: capacity, counts: make(map[string]int, capacity)}
}

func (c *logBoundedCounter) add(key string) {
	if key == "" {
		return
	}
	if _, ok := c.counts[key]; ok {
		c.counts[key]++
		return
	}
	if len(c.counts) < c.capacity {
		c.counts[key] = 1
		return
	}
	for k, n := range c.counts {
		if n <= 1 {
			delete(c.counts, k)
			continue
		}
		c.counts[k] = n - 1
	}
	if len(c.counts) < c.capacity {
		c.counts[key] = 1
	}
}

func (c *logBoundedCounter) top(n int) []agentapi.LogCounter {
	out := make([]agentapi.LogCounter, 0, len(c.counts))
	for value, count := range c.counts {
		out = append(out, agentapi.LogCounter{Value: value, Count: count})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Count != out[j].Count {
			return out[i].Count > out[j].Count
		}
		return out[i].Value < out[j].Value
	})
	if len(out) > n {
		out = out[:n]
	}
	return out
}

// handleLogErrors answers GET /v1/logs/errors?source=&lines=. It reads the same
// bounded tail as /query and keeps only error/warning lines.
func (s *APIServer) handleLogErrors(w http.ResponseWriter, r *http.Request, rid string) {
	if !s.logsAPIWired(w, rid) {
		return
	}
	src, ok := s.pickLogSource(w, r, rid)
	if !ok {
		return
	}
	lines, _, err := s.readLogTail(src, logLinesArg(r))
	if err != nil {
		writeLogReadError(w, err, rid)
		return
	}
	writeAPIJSON(w, http.StatusOK, agentapi.Envelope{
		OK: true,
		Data: agentapi.LogErrorBuckets{
			Source: src.id, Buckets: aggregateLogErrors(lines, logErrorTopN),
		},
		RequestID: rid,
	})
}

var (
	logFingerprintStamp = regexp.MustCompile(`^\d{4}[-/]\d{2}[-/]\d{2}[T ][0-9:.,+ -]+`)
	logFingerprintHex   = regexp.MustCompile(`\b[0-9a-f]{8,}\b`)
	logFingerprintNum   = regexp.MustCompile(`[0-9]+`)
	logFingerprintSpace = regexp.MustCompile(`\s+`)

	// Structured levels (slog/Zap) and the bracketed levels of an nginx error
	// log. An empty error= field on an INFO line must not match.
	logErrorLevel = regexp.MustCompile(
		`(?i)(\blevel=(error|warn|warning|fatal|critical|panic|emerg|alert)\b|` +
			`\[(error|warn|warning|crit|critical|alert|emerg)\])`)
)

// aggregateLogErrors groups error/warning lines by fingerprint, biggest group
// first. The sample is the first occurrence, so it stays reproducible.
func aggregateLogErrors(lines []string, top int) []agentapi.LogErrorBucket {
	counts := make(map[string]*agentapi.LogErrorBucket)
	for _, line := range lines {
		if strings.TrimSpace(line) == "" || !logErrorLevel.MatchString(line) {
			continue
		}
		fp := logFingerprint(line)
		if fp == "" {
			continue
		}
		b, ok := counts[fp]
		if !ok {
			b = &agentapi.LogErrorBucket{Fingerprint: fp, Sample: line}
			counts[fp] = b
		}
		b.Count++
	}
	out := make([]agentapi.LogErrorBucket, 0, len(counts))
	for _, b := range counts {
		out = append(out, *b)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Count != out[j].Count {
			return out[i].Count > out[j].Count
		}
		return out[i].Fingerprint < out[j].Fingerprint
	})
	if len(out) > top {
		out = out[:top]
	}
	return out
}

// logFingerprint strips the parts that differ between two occurrences of the
// same error: timestamp, ids, numbers and whitespace. Nginx's slash dates and
// slog's RFC3339 stamps both disappear.
func logFingerprint(line string) string {
	s := logFingerprintStamp.ReplaceAllString(line, "")
	s = logFingerprintHex.ReplaceAllString(s, "<id>")
	s = logFingerprintNum.ReplaceAllString(s, "<n>")
	s = logFingerprintSpace.ReplaceAllString(strings.TrimSpace(s), " ")
	if len(s) > logFingerprintMax {
		s = s[:logFingerprintMax]
	}
	return s
}
