package logs

// Site access-log summaries. The reader is the same bounded tail window as the
// rest of this module; aggregation is in-memory and never persists a rollup.

import (
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

type Counter struct {
	Value string `json:"value"`
	Count int    `json:"count"`
}

type HourCount struct {
	Hour     string `json:"hour"`
	Requests int    `json:"requests"`
	Bytes    int64  `json:"bytes"`
}

type Summary struct {
	Source    string         `json:"source"`
	Window    int64          `json:"window"`
	Lines     int            `json:"lines"`
	Status    map[string]int `json:"status"`
	TopURLs   []Counter      `json:"top_urls"`
	TopIPs    []Counter      `json:"top_ips"`
	Hours     []HourCount    `json:"hours"`
	UserAgent []Counter      `json:"user_agents"`
}

// nginx's default combined format: remote_addr, time_local, request, status,
// body_bytes_sent, referer, user_agent.
var accessLine = regexp.MustCompile(`^(\S+) \S+ \S+ \[([^\]]+)\] "([^"]*)" (\d{3}) (\d+|-) "([^"]*)" "([^"]*)"`)

func summarizeSource(src Source, window int64) (Summary, error) {
	if src.Kind != KindFile {
		return Summary{}, &logErr{code: "not_file", msg: "summary requires a file source"}
	}
	if src.Stream != "" && src.Stream != "access" {
		return Summary{}, &logErr{code: "not_access_log", msg: "summary requires an access log"}
	}
	if window <= 0 {
		window = analyticsWindow
	}
	if window > maxAnalyticsWindow {
		window = maxAnalyticsWindow
	}
	lines, err := readTailWindow(src.Path, window)
	if err != nil {
		return Summary{}, err
	}
	b := newSummaryBuilder(src.ID, window, len(lines))
	for _, line := range lines {
		b.add(line)
	}
	return b.finish(), nil
}

type summaryBuilder struct {
	out   Summary
	urls  map[string]int
	ips   map[string]int
	uas   map[string]int
	hours map[string]*HourCount
}

func newSummaryBuilder(source string, window int64, lines int) *summaryBuilder {
	return &summaryBuilder{
		out:   Summary{Source: source, Window: window, Lines: lines, Status: map[string]int{}},
		urls:  map[string]int{},
		ips:   map[string]int{},
		uas:   map[string]int{},
		hours: map[string]*HourCount{},
	}
}

func (b *summaryBuilder) add(line string) {
	m := accessLine.FindStringSubmatch(line)
	if m == nil {
		return
	}
	ip, stamp, request, status, bytesText, ua := m[1], m[2], m[3], m[4], m[5], m[7]
	b.out.Status[status]++
	b.ips[ip]++
	b.uas[ua]++
	if path := requestPath(request); path != "" {
		b.urls[path]++
	}
	bytes, _ := strconv.ParseInt(bytesText, 10, 64)
	hour := "unknown"
	if t, err := time.Parse("02/Jan/2006:15:04:05 -0700", stamp); err == nil {
		hour = t.UTC().Format("2006-01-02T15:00Z")
	}
	h := b.hours[hour]
	if h == nil {
		h = &HourCount{Hour: hour}
		b.hours[hour] = h
	}
	h.Requests++
	h.Bytes += bytes
}

func (b *summaryBuilder) finish() Summary {
	b.out.TopURLs = topCounters(b.urls, 20)
	b.out.TopIPs = topCounters(b.ips, 20)
	b.out.UserAgent = topCounters(b.uas, 20)
	b.out.Hours = make([]HourCount, 0, len(b.hours))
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

func requestPath(request string) string {
	fields := strings.Fields(request)
	if len(fields) < 2 {
		return ""
	}
	raw := fields[1]
	if u, err := url.Parse(raw); err == nil {
		if u.Path != "" {
			return u.Path
		}
	}
	if i := strings.IndexByte(raw, '?'); i >= 0 {
		raw = raw[:i]
	}
	return raw
}

func topCounters(m map[string]int, top int) []Counter {
	out := make([]Counter, 0, len(m))
	for value, count := range m {
		out = append(out, Counter{Value: value, Count: count})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Count != out[j].Count {
			return out[i].Count > out[j].Count
		}
		return out[i].Value < out[j].Value
	})
	if len(out) > top {
		out = out[:top]
	}
	return out
}
